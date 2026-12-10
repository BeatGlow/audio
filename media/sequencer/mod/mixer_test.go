package mod_test

import (
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

func TestInstrumentOnlyRowSwapsPCMAtTheEndOfTheCurrentDMAPass(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	first := make([]float64, 700)
	for i := range first {
		first[i] = 0.25
		if i >= 600 {
			first[i] = 0.5
		}
	}
	second := make([]float64, 120)
	for i := range second {
		second[i] = -0.5
		if i < 16 {
			second[i] = 0.625
		}
	}
	m.Samples[0] = mod.Sample{
		Length: 700, Volume: 64, LoopLength: 600, PCM: audio.Buffer[float64]{first},
	}
	m.Samples[1] = mod.Sample{
		Length: 120, Volume: 64, LoopStart: 16, LoopLength: 64, PCM: audio.Buffer[float64]{second},
	}
	m.Patterns[0][0][0] = mod.Cell{Sample: 1, Period: 428}
	m.Patterns[0][0][3] = mod.Cell{Effect: 0xf, Param: 1}
	m.Patterns[0][1][0] = mod.Cell{Sample: 2}

	player := newMODTestPlayer(t, m)
	got := readMODTestFrames(t, player, 4500)
	const firstReplacementFrame = 4055
	if got[0][1200] != 0.25 || got[0][3800] != 0.5 || got[0][firstReplacementFrame-7] != 0.5 ||
		got[0][firstReplacementFrame+2] != -0.5 || got[0][4400] != -0.5 {
		t.Fatalf("expected the first sample's tail followed by the replacement loop, got %v",
			[]float64{got[0][1200], got[0][3800], got[0][firstReplacementFrame-7], got[0][firstReplacementFrame+2], got[0][4400]})
	}
	if got[1][3800] != 0 || got[1][4400] != 0 {
		t.Fatal("the left DMA channel leaked the sample into the right PCM plane")
	}
}

func TestLoopedInstrumentRestartsFromTheAttackAfterEmptyDMA(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	attack := make([]float64, 96)
	for i := 2; i < len(attack); i++ {
		attack[i] = -0.5
		if i < 16 {
			attack[i] = 0.5
		}
	}
	m.Samples[1] = mod.Sample{
		Length: 96, Volume: 64, LoopStart: 16, LoopLength: 80, PCM: audio.Buffer[float64]{attack},
	}
	m.Patterns[0][0][0] = mod.Cell{Sample: 1, Period: 428}
	m.Patterns[0][0][3] = mod.Cell{Effect: 0xf, Param: 1}
	m.Patterns[0][1][0] = mod.Cell{Sample: 2}
	m.Patterns[0][1][1] = mod.Cell{Sample: 2, Period: 428}
	replay, config, err := mod.NewReplay[float64](m, mod.WithPaula())
	if err != nil {
		t.Fatal(err)
	}
	player := makeMODTestPlayer(t, replay, config)
	pcm := readMODTestFrames(t, player, 1800)
	if pcm[0][1010] < 0.2 || pcm[1][1010] < 0.2 {
		t.Fatalf("expected both channels to play the positive attack, got %.3f and %.3f", pcm[0][1010], pcm[1][1010])
	}
	for frame := 960; frame < 1800; frame++ {
		if difference := math.Abs(pcm[0][frame] - pcm[1][frame]); difference > 0.002 {
			t.Fatalf("empty DMA swap is out of sync with a fresh note at frame %d: error %.4f", frame, difference)
		}
	}
}

func TestLEDFilterAffectsBothStereoOutputsAndRestartsDeterministically(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	wave := make([]float64, 64)
	for i := range wave {
		wave[i] = 0.5 - float64(i%2)
	}
	m.Samples[0] = mod.Sample{
		Length: 64, Volume: 64, LoopLength: 64, PCM: audio.Buffer[float64]{wave},
	}
	m.Patterns[0][0][0] = mod.Cell{Sample: 1, Period: 113}
	m.Patterns[0][0][1] = mod.Cell{Sample: 1, Period: 113}
	m.Patterns[0][0][2] = mod.Cell{Effect: 0xe, Param: 0x00}
	m.Patterns[0][0][3] = mod.Cell{Effect: 0xf, Param: 1}
	m.Patterns[0][1][2] = mod.Cell{Effect: 0xe, Param: 0x01}

	player := newMODTestPlayer(t, m)
	got := readMODTestFrames(t, player, 1800)
	for ch, plane := range got {
		filtered, bypassed := pcmRMS(plane[300:900]), pcmRMS(plane[1200:1800])
		if bypassed < 0.2 || filtered > bypassed*0.2 {
			t.Fatalf("channel %d LED filter did not attenuate the waveform: on=%g off=%g", ch, filtered, bypassed)
		}
	}
	if err := player.SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	restarted := readMODTestFrames(t, player, 1800)
	for ch, plane := range got {
		if !slices.Equal(plane, restarted[ch]) {
			t.Fatalf("channel %d mix changed after seeking across an LED filter change", ch)
		}
	}
}

func TestLoopInversionLeavesTheModuleReusableAfterPlaybackAndSeek(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	pcm := []float64{0.5, 0.5, 0.5, 0.5}
	m.Samples[0] = mod.Sample{
		Length: 4, Volume: 64, LoopLength: 4, PCM: audio.Buffer[float64]{pcm},
	}
	m.Patterns[0][0][0] = mod.Cell{Sample: 1, Period: 428, Effect: 0xe, Param: 0xff}

	player := newMODTestPlayer(t, m)
	got := readMODTestFrames(t, player, 3600)
	if got[0][0] != 0.5 || got[0][6] >= -0.4 {
		t.Fatalf("EFx did not invert the second loop byte: %v", got[0][:7])
	}
	if !slices.Equal(pcm, []float64{0.5, 0.5, 0.5, 0.5}) {
		t.Fatalf("rendering changed the source PCM: %v", pcm)
	}

	fromAnotherReplay := readMODTestFrames(t, newMODTestPlayer(t, m), 3600)
	if !slices.Equal(got[0], fromAnotherReplay[0]) {
		t.Fatal("the first replay's sample mutation leaked into another replay")
	}
	if err := player.SeekFrame(0); err != nil {
		t.Fatal(err)
	}
	fromRewind := readMODTestFrames(t, player, 3600)
	if !slices.Equal(got[0], fromRewind[0]) {
		t.Fatal("seeking left previously inverted bytes in the sample loop")
	}
}

func TestPaulaSeekRebuildsLoopMutationAndFilterHistory(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	m.Samples[0] = mod.Sample{
		Length: 4, Volume: 64, LoopLength: 4,
		PCM: audio.Buffer[float64]{{0.5, 0.5, 0.5, 0.5}},
	}
	m.Patterns[0][0][0] = mod.Cell{Sample: 1, Period: 428, Effect: 0xe, Param: 0xff}
	m.Patterns[0][0][3] = mod.Cell{Effect: 0xf, Param: 1}
	m.Patterns[0][1][2] = mod.Cell{Effect: 0xe, Param: 0x00}
	m.Patterns[0][2][0] = mod.Cell{Sample: 1, Period: 360}
	m.Patterns[0][3][2] = mod.Cell{Effect: 0xe, Param: 0x01}

	r, config, err := mod.NewReplay[float64](m, mod.WithPaula())
	if err != nil {
		t.Fatal(err)
	}
	player := makeMODTestPlayer(t, r, config)
	got := readMODTestFrames(t, player, 4600)
	if slices.Min(got[0][:900]) >= -0.15 {
		t.Fatal("the native render never played an inverted loop byte")
	}

	const seekFrame, frames = 1377, 2400
	if err := player.SeekFrame(seekFrame); err != nil {
		t.Fatal(err)
	}
	fromSeek := readMODTestFrames(t, player, frames)
	for ch, plane := range got {
		if !slices.Equal(fromSeek[ch], plane[seekFrame:seekFrame+frames]) {
			t.Fatalf("channel %d PCM changed after seeking between an LED filter change and a note restart", ch)
		}
	}
}

func newMODTestPlayer(t *testing.T, m *mod.Module) *sequencer.Player[float64] {
	t.Helper()
	r, config, err := mod.NewReplay[float64](m, mod.WithSoftware())
	if err != nil {
		t.Fatal(err)
	}
	return makeMODTestPlayer(t, r, config)
}

func makeMODTestPlayer(t *testing.T, r *mod.Replay[float64], config sequencer.ReplayConfig[float64]) *sequencer.Player[float64] {
	t.Helper()
	player, err := sequencer.NewReplayPlayer(audio.Format{
		RateHz:   48000,
		Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
	}, r, config)
	if err != nil {
		t.Fatal(err)
	}
	return player
}

func readMODTestFrames(t *testing.T, player *sequencer.Player[float64], n int) audio.Buffer[float64] {
	t.Helper()
	got := audio.Buffer[float64]{make([]float64, n), make([]float64, n)}
	if count, err := player.ReadFrames(got); err != nil || count != n {
		t.Fatalf("replayed %d of %d frames: %v", count, n, err)
	}
	return got
}

func pcmRMS(samples []float64) float64 {
	var energy float64
	for _, s := range samples {
		energy += s * s
	}
	return math.Sqrt(energy / float64(len(samples)))
}
