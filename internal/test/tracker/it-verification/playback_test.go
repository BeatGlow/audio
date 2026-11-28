package main

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/it"
)

func constantInstrumentSong(rows int) *it.Module {
	pattern := make(it.Pattern, rows)
	sample := it.Sample{
		GlobalVolume: 64, Volume: 64, C5Speed: 8363,
		Flags: 17, Length: 4, LoopEnd: 4, PCM: audio.Buffer[float64]{{.2, .2, .2, .2}},
	}
	instrument := it.Instrument{GlobalVolume: 128, Pan: 128, NewNoteAction: 1}
	for i := range instrument.Keys {
		instrument.Keys[i] = it.Key{Note: uint8(i), Sample: 1}
	}
	song := &it.Module{
		Orders: []uint8{0, 255}, Patterns: []it.Pattern{pattern}, Speed: 4, BPM: 125,
		GlobalVolume: 128, MixVolume: 128, Separation: 128, Flags: 1 | 4 | 8,
		Samples: []it.Sample{sample}, Instruments: []it.Instrument{instrument},
	}
	song.ChannelPan[0], song.ChannelVolume[0] = 32, 64
	return song
}

func TestITPastNoteCutLeavesTheForegroundPlaying(t *testing.T) {
	song := constantInstrumentSong(3)
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 1, Note: 64}
	song.Patterns[0][2][0] = it.Cell{Mask: 8, Command: 19, Param: 0x70}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("instrument replay ended with %s, %v", out.terminal, err)
	}
	const rowFrames = 4 * 960
	first := out.samples[32]
	second := out.samples[2*rowFrames+32]
	third := out.samples[4*rowFrames+32]
	if first <= .01 || math.Abs(float64(second-2*first)) > .00001 || math.Abs(float64(third-first)) > .00001 {
		t.Fatalf("foreground, overlapping notes and past-note cut rendered %g, %g, %g", first, second, third)
	}
}

func TestITDetachedNoteReturnsToItsBasePitch(t *testing.T) {
	song := constantInstrumentSong(2)
	pcm := make([]float64, 16384)
	for i := range pcm {
		pcm[i] = .1 + float64(i)/40000
	}
	sample := &song.Samples[0]
	sample.PCM = audio.Buffer[float64]{pcm}
	sample.Length, sample.LoopEnd, sample.C5Speed = int64(len(pcm)), int64(len(pcm)), 48000
	song.Patterns[0][0][0] = it.Cell{Mask: 11, Note: 60, Instrument: 1, Command: 8, Param: 0x4f}
	song.Patterns[0][1][0] = it.Cell{Mask: 5, Note: 60, Volume: 0}
	for _, wav := range []bool{false, true} {
		out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: wav})
		if err != nil || out.terminal != "EOF" {
			t.Fatalf("detached note ended with %s, %v (WAV profile %t)", out.terminal, err, wav)
		}
		const start, end = 6 * 960, 7 * 960
		got := math.Abs(float64(out.samples[2*end] - out.samples[2*start]))
		want := float64(end-start) / 40000
		if wav {
			want /= 2
		}
		if math.Abs(got-want) > .0002 {
			t.Errorf("detached note advanced by %g sample amplitude, want %g (WAV profile %t)", got, want, wav)
		}
	}
}

func TestITRowDelayAndNoteDelayKeepTheNativeTickBoundaries(t *testing.T) {
	song := constantInstrumentSong(2)
	song.BPM = 127
	song.Patterns[0][0][0] = it.Cell{Mask: 11, Note: 60, Instrument: 1, Command: 19, Param: 0xd2}
	song.Patterns[0][0][1] = it.Cell{Mask: 8, Command: 19, Param: 0xe1}
	const rate = 44100
	const tickFrames = rate * 5 / (2 * 127)
	options := it.ReplayOptions{ImpulseTrackerWAV: true}
	small, err := render(song, rate, rate, 113, true, options)
	if err != nil || small.terminal != "EOF" {
		t.Fatalf("delayed replay ended with %s, %v", small.terminal, err)
	}
	large, err := render(song, rate, rate, 1024, true, options)
	if err != nil || !slices.Equal(small.samples, large.samples) || !slices.Equal(small.ticks, large.ticks) {
		t.Fatalf("the read size changed delayed replay, %v", err)
	}
	if len(small.ticks) != 12 || small.ticks[8].Position.Row != 1 || small.ticks[8].Frame != 8*tickFrames {
		t.Fatalf("row delay did not extend the first row: %+v", small.ticks)
	}
	for _, sample := range small.samples[:4*tickFrames] {
		if sample != 0 {
			t.Fatal("the delayed note sounded before tick 2")
		}
	}
	if small.samples[4*tickFrames+128] == 0 {
		t.Fatal("the delayed note stayed silent on tick 2")
	}
}

func TestITFirstPassStopsAtTheJumpBackToItsBeginning(t *testing.T) {
	song := constantInstrumentSong(2)
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 8, Command: 2}
	const rate, firstPassFrames = 48000, 8 * 960
	first, err := render(song, rate, rate, 113, false, it.ReplayOptions{StopAfterLoop: true})
	if err != nil || first.terminal != "EOF" || !first.stoppedAtRestart || first.frames != firstPassFrames {
		t.Fatalf("first pass rendered %d frames and ended with %s, %v", first.frames, first.terminal, err)
	}
	looping, err := render(song, rate, rate, 113, false, it.ReplayOptions{})
	if err != nil || looping.terminal != "duration bound" || looping.frames != rate {
		t.Fatalf("native restart rendered %d frames and ended with %s, %v", looping.frames, looping.terminal, err)
	}
}

func TestITWAVDriverKeepsNotesFasterThanTheOutputRateAudible(t *testing.T) {
	song := constantInstrumentSong(1)
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 119, Instrument: 1}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("high note ended with %s, %v", out.terminal, err)
	}
	var peak float32
	for _, sample := range out.samples {
		peak = max(peak, sample, -sample)
	}
	if peak < .05 {
		t.Fatalf("a high note silenced the IT WAV voice: peak %g", peak)
	}
}

func TestITWAVDriverWrapsTheMixBeforeClipping(t *testing.T) {
	song := constantInstrumentSong(1)
	song.Flags = 1 | 8
	song.Speed = 8
	song.Samples[0].PCM = audio.Buffer[float64]{{.75, .75, .75, .75}}
	negative := song.Samples[0]
	negative.PCM = audio.Buffer[float64]{{-.75, -.75, -.75, -.75}}
	song.Samples = append(song.Samples, negative)
	for ch := range 12 {
		song.ChannelVolume[ch] = 64
		song.ChannelPan[ch] = uint8(ch/6) * 64
		song.Patterns[0][0][ch] = it.Cell{Mask: 3, Note: 60, Instrument: uint8(ch/6) + 1}
	}
	for _, wav := range []bool{true, false} {
		out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: wav})
		if err != nil || out.terminal != "EOF" {
			t.Fatalf("loud mix ended with %s, %v (WAV profile %t)", out.terminal, err, wav)
		}
		left, right := out.samples[len(out.samples)-2], out.samples[len(out.samples)-1]
		if left != 1 || right != -1 {
			t.Errorf("loud mix rendered [%g, %g], want [1, -1] (WAV profile %t)", left, right, wav)
		}
	}
}

func TestITHighLinearPitchStillAdvancesTheVolumeEnvelope(t *testing.T) {
	song := constantInstrumentSong(1)
	song.Samples[0].C5Speed = 600000
	song.Instruments[0].VolumeEnvelope = it.Envelope{Flags: 1, Points: []it.EnvelopePoint{
		{Tick: 0, Value: 64}, {Tick: 1, Value: 32}, {Tick: 2, Value: 0},
	}}
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	for _, wav := range []bool{false, true} {
		out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: wav})
		if err != nil || out.terminal != "EOF" {
			t.Fatalf("high linear note ended with %s, %v (WAV profile %t)", out.terminal, err, wav)
		}
		const tick = 960
		first := math.Abs(float64(out.samples[2*(tick-1)]))
		second := math.Abs(float64(out.samples[2*(2*tick-1)]))
		last := math.Abs(float64(out.samples[2*(4*tick-1)]))
		if first < .05 || math.Abs(second-first/2) > .001 || last > .001 {
			t.Errorf("high linear note rendered %g, %g, %g for full, half, and zero gain (WAV profile %t)", first, second, last, wav)
		}
	}
}

func TestITOutOfRangeOffsetLeavesTheNewNoteAtItsStart(t *testing.T) {
	song := constantInstrumentSong(1)
	song.Patterns[0][0][0] = it.Cell{Mask: 11, Note: 60, Instrument: 1, Command: 15, Param: 1}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("offset replay ended with %s, %v", out.terminal, err)
	}
	if out.samples[0] <= .1 {
		t.Fatalf("an out-of-range offset suppressed a newly triggered note: got %g", out.samples[0])
	}
}

func TestITDuplicateEnvelopeTicksEachGetAPlaybackTick(t *testing.T) {
	song := constantInstrumentSong(1)
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Instruments[0].VolumeEnvelope = it.Envelope{
		Flags: 1,
		Points: []it.EnvelopePoint{
			{Tick: 0, Value: 64}, {Tick: 1, Value: 64}, {Tick: 1, Value: 32},
		},
	}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("envelope replay ended with %s, %v", out.terminal, err)
	}
	const tickFrames = 960
	want := []float32{.2, .2, .1, .1}
	for tick, level := range want {
		if got := out.samples[2*tick*tickFrames]; math.Abs(float64(got-level)) > .00001 {
			t.Errorf("tick %d rendered %g, want %g", tick, got, level)
		}
	}
}

func TestITCompatiblePortamentoCarriesTheCutVoicesLastEnvelopeTick(t *testing.T) {
	song := constantInstrumentSong(3)
	song.Speed = 1
	song.Flags |= 32
	song.Instruments[0].NewNoteAction = 0
	song.Instruments[0].VolumeEnvelope = it.Envelope{
		Flags: 9, Points: []it.EnvelopePoint{{Tick: 0, Value: 64}, {Tick: 4, Value: 0}},
	}
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 1, Note: 60}
	song.Patterns[0][2][0] = it.Cell{Mask: 11, Note: 60, Instrument: 1, Command: 7, Param: 1}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("portamento replay ended with %s, %v", out.terminal, err)
	}
	const tickFrames = 960
	// At row two the carried volume envelope reads level 32 out of 64.
	// Check near the end of the tick, after the mix ramp approaches that gain.
	if got := out.samples[2*(3*tickFrames-1)]; math.Abs(float64(got+.05)) > .003 {
		t.Fatalf("portamento carried the wrong envelope level: rendered %g", got)
	}
}

func TestITWAVDriverRampsBetweenRetriggeredSampleCursors(t *testing.T) {
	song := constantInstrumentSong(2)
	song.Speed = 1
	song.Flags &^= 4
	sample := &song.Samples[0]
	pcm := make([]float64, 2048)
	for i := range pcm {
		pcm[i] = .2
		if i < 64 {
			pcm[i] = .8
		}
	}
	sample.C5Speed = 48000
	sample.PCM = audio.Buffer[float64]{pcm}
	sample.Length, sample.LoopEnd = int64(len(pcm)), int64(len(pcm))
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 8, Command: 17, Param: 1}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("retrigger replay ended with %s, %v", out.terminal, err)
	}
	const retrigger = 960
	before := out.samples[2*(retrigger-1)]
	first, later := out.samples[2*retrigger], out.samples[2*(retrigger+40)]
	if math.Abs(float64(first-before)) > .001 || later >= before-.025 {
		t.Fatalf("retrigger ramp rendered %g before the row, then %g and %g", before, first, later)
	}
}

func TestITWAVDriverPortamentoReplacesThePreviousSampleCursor(t *testing.T) {
	song := constantInstrumentSong(2)
	song.Speed = 1
	song.Flags &^= 4
	replacement := song.Samples[0]
	replacement.PCM = audio.Buffer[float64]{{-.2, -.2, -.2, -.2}}
	song.Samples = append(song.Samples, replacement)
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 11, Note: 60, Instrument: 2, Command: 7, Param: 1}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("portamento replay ended with %s, %v", out.terminal, err)
	}
	const replacementFrame = 960
	before := out.samples[2*(replacementFrame-1)]
	first, later := out.samples[2*replacementFrame], out.samples[2*(replacementFrame+40)]
	if before > -.07 || math.Abs(float64(first)) > .001 || later < .01 {
		t.Fatalf("sample replacement rendered %g before the row, then %g and %g", before, first, later)
	}
}

func TestITWAVDriverCutRampUsesTheBasePitchAfterArpeggio(t *testing.T) {
	song := constantInstrumentSong(2)
	song.Speed = 3
	clip := make([]float64, 64)
	for i := range clip {
		clip[i] = .8 * math.Sin(2*math.Pi*float64(i)/float64(len(clip)))
	}
	sample := &song.Samples[0]
	sample.PCM = audio.Buffer[float64]{clip}
	sample.Length, sample.LoopEnd, sample.C5Speed = 64, 64, 48000
	song.Patterns[0][0][0] = it.Cell{Mask: 11, Note: 60, Instrument: 1, Command: 10, Param: 3}
	song.Patterns[0][1][0] = it.Cell{Mask: 1, Note: 254}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("arpeggio and cut ended with %s, %v", out.terminal, err)
	}
	const cut = 3 * 960
	// The base note crosses zero twice per 64 frames. The last tick of
	// the arpeggio was three semitones above that pitch.
	crossings := 0
	for frame := cut + 1; frame < cut+640; frame++ {
		if (out.samples[2*frame] < 0) != (out.samples[2*(frame-1)] < 0) {
			crossings++
		}
	}
	if crossings < 19 || crossings > 21 {
		t.Fatalf("cut ramp had %d crossings in ten base-pitch periods", crossings)
	}
}

func TestITWAVDriverSampleEndTailSurvivesTickBoundariesAndSeeking(t *testing.T) {
	song := constantInstrumentSong(3)
	song.Speed = 1
	song.Flags &^= 4
	sample := &song.Samples[0]
	clip := make([]float64, 512)
	for i := range clip {
		clip[i] = .8
	}
	sample.PCM = audio.Buffer[float64]{clip}
	sample.Flags, sample.Length, sample.LoopEnd, sample.C5Speed = 1, 512, 0, 48000
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	options := it.ReplayOptions{ImpulseTrackerWAV: true}
	out, err := render(song, 48000, 48000, 113, true, options)
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("one-shot replay ended with %s, %v", out.terminal, err)
	}
	const boundary = 960
	before, after := out.samples[2*(boundary-1)], out.samples[2*boundary]
	if before > -.1 || math.Abs(float64(after-before)) > .001 {
		t.Fatalf("sample-end tail changed at the tick boundary from %g to %g", before, after)
	}
	replay, config, err := it.NewReplayWithOptions[float32](song, options)
	if err != nil {
		t.Fatal(err)
	}
	player, err := tracker.NewReplayPlayer(audio.PCMFormat{
		RateHz: 48000, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	const target = 25 * time.Millisecond
	if at, err := player.SeekTime(target); err != nil || at != target {
		t.Fatalf("seek reached %v, %v", at, err)
	}
	buffer := audio.Buffer[float32]{make([]float32, 137), make([]float32, 137)}
	if n, err := player.ReadFrames(buffer); n != buffer.Samples() || err != nil {
		t.Fatalf("read after seek returned %d frames, %v", n, err)
	}
	const firstFrame = 1200
	for i := range buffer[0] {
		if buffer[0][i] != out.samples[2*(firstFrame+i)] || buffer[1][i] != out.samples[2*(firstFrame+i)+1] {
			t.Fatalf("sample-end tail changed after seek at frame %d", firstFrame+i)
		}
	}
}

func TestITPortamentoToAnEmptySampleStopsThePreviousVoice(t *testing.T) {
	song := constantInstrumentSong(2)
	song.Speed = 1
	song.Flags &^= 4
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 11, Note: 64, Instrument: 2, Command: 7, Param: 1}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("empty-slot replay ended with %s, %v", out.terminal, err)
	}
	const rowFrames = 960
	if out.samples[2*(rowFrames-1)] > -.07 {
		t.Fatal("the note before the portamento was silent")
	}
	for _, sample := range out.samples[2*rowFrames:] {
		if sample != 0 {
			t.Fatalf("the empty sample slot left the previous voice playing: %g", sample)
		}
	}
}

func TestITEmptyInstrumentSampleAppliesThePreviousNewNoteAction(t *testing.T) {
	song := constantInstrumentSong(3)
	song.Instruments[0].Keys[64].Sample = 2
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 1, Note: 64}
	song.Patterns[0][2][0] = it.Cell{Mask: 1, Note: 60}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("empty instrument sample replay ended with %s, %v", out.terminal, err)
	}
	const rowFrames = 4 * 960
	first, second, third := out.samples[2*(rowFrames-1)], out.samples[2*(2*rowFrames-1)], out.samples[2*(3*rowFrames-1)]
	if first > -.07 || math.Abs(float64(second-first)) > .001 || math.Abs(float64(third-2*first)) > .001 {
		t.Fatalf("continuing note rendered %g before the empty slot, then %g and %g", first, second, third)
	}
}

func TestITOldEffectsNoteOffAppliesPanWithoutReplacingSampleGain(t *testing.T) {
	song := constantInstrumentSong(2)
	song.Flags |= 16
	song.Samples[0].Pan = 128
	defaults := song.Samples[0]
	defaults.Pan = 192
	song.Samples = append(song.Samples, defaults)
	instrument := song.Instruments[0]
	instrument.GlobalVolume = 8
	song.Instruments = append(song.Instruments, instrument)
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 3, Note: 255, Instrument: 2}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("old-effects note-off replay ended with %s, %v", out.terminal, err)
	}
	const rowFrames = 4 * 960
	left := out.samples[2*(rowFrames-1)]
	afterLeft, afterRight := out.samples[2*(2*rowFrames-1)], out.samples[2*(2*rowFrames-1)+1]
	if out.samples[2*rowFrames] != 0 || out.samples[2*rowFrames+1] != 0 {
		t.Fatal("old-effects note-off did not reset the WAV mix ramp")
	}
	if left > -.18 || math.Abs(float64(afterLeft)) > .001 || math.Abs(float64(afterRight-left)) > .001 {
		t.Fatalf("note-off changed gain or missed the default pan: left %g before, L/R %g/%g after", left, afterLeft, afterRight)
	}
}

func TestITPortamentoDefersInstrumentRandomization(t *testing.T) {
	song := constantInstrumentSong(4)
	newInstrument := song.Instruments[0]
	newInstrument.RandomPan = 48
	song.Instruments = append(song.Instruments, newInstrument)
	song.ChannelVolume[0] = 0
	song.ChannelPan[1], song.ChannelVolume[1] = 32, 64
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 11, Note: 61, Instrument: 2, Command: 7, Param: 4}
	song.Patterns[0][2][1] = it.Cell{Mask: 3, Note: 60, Instrument: 2}
	song.Patterns[0][3][0] = it.Cell{Mask: 4, Volume: 0}
	song.Patterns[0][3][1] = it.Cell{Mask: 3, Note: 60, Instrument: 2}
	options := it.ReplayOptions{ImpulseTrackerWAV: true}
	changed, err := render(song, 48000, 48000, 113, true, options)
	if err != nil || changed.terminal != "EOF" {
		t.Fatalf("portamento replay ended with %s, %v", changed.terminal, err)
	}
	song.Patterns[0][1][0] = it.Cell{}
	control, err := render(song, 48000, 48000, 113, true, options)
	if err != nil || control.terminal != "EOF" {
		t.Fatalf("control replay ended with %s, %v", control.terminal, err)
	}
	const thirdRow, fourthRow = 2 * 4 * 960 * 2, 3 * 4 * 960 * 2
	if !slices.Equal(changed.samples[thirdRow:fourthRow], control.samples[thirdRow:fourthRow]) {
		t.Error("portamento consumed the random pan of the next note on another channel")
	}
	if slices.Equal(changed.samples[fourthRow:], control.samples[fourthRow:]) {
		t.Error("the next ordinary cell did not apply the pending instrument variation")
	}
}

func TestITVolumeColumnPanDoesNotConsumeNewNoteVariation(t *testing.T) {
	song := constantInstrumentSong(2)
	song.Instruments[0].RandomPan = 48
	song.ChannelVolume[0] = 0
	song.ChannelPan[1], song.ChannelVolume[1] = 32, 64
	song.Patterns[0][0][0] = it.Cell{Mask: 7, Note: 60, Instrument: 1, Volume: 152}
	song.Patterns[0][1][1] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	options := it.ReplayOptions{ImpulseTrackerWAV: true}
	panned, err := render(song, 48000, 48000, 113, true, options)
	if err != nil || panned.terminal != "EOF" {
		t.Fatalf("volume-column pan replay ended with %s, %v", panned.terminal, err)
	}
	song.Patterns[0][0][0] = it.Cell{}
	control, err := render(song, 48000, 48000, 113, true, options)
	if err != nil || control.terminal != "EOF" {
		t.Fatalf("control replay ended with %s, %v", control.terminal, err)
	}
	if !slices.Equal(panned.samples, control.samples) {
		t.Error("a panned note in the muted mix consumed the next channel's random pan")
	}
}

func TestITWAVDriverInstrumentPortamentoKeepsTheMixRamp(t *testing.T) {
	song := constantInstrumentSong(2)
	song.Samples = append(song.Samples, song.Samples[0])
	instrument := song.Instruments[0]
	instrument.Keys[60].Sample = 2
	song.Instruments = append(song.Instruments, instrument)
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 11, Note: 60, Instrument: 2, Command: 7, Param: 1}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("instrument portamento ended with %s, %v", out.terminal, err)
	}
	const rowFrames = 4 * 960
	before, after := out.samples[2*(rowFrames-1)], out.samples[2*rowFrames]
	if before > -.07 || math.Abs(float64(after-before)) > .001 {
		t.Fatalf("instrument sample swap changed the mix ramp from %g to %g", before, after)
	}
}

func TestITWAVDriverInstrumentPortamentoKeepsTheReleasedLoop(t *testing.T) {
	song := constantInstrumentSong(3)
	sample := &song.Samples[0]
	sample.Flags |= 32
	sample.Length, sample.SustainStart, sample.SustainEnd = 8, 4, 8
	sample.PCM = audio.Buffer[float64]{{.2, .2, .2, .2, .8, .8, .8, .8}}
	song.Instruments = append(song.Instruments, song.Instruments[0])
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 1, Note: 255}
	song.Patterns[0][2][0] = it.Cell{Mask: 11, Note: 60, Instrument: 2, Command: 7, Param: 1}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("instrument portamento ended with %s, %v", out.terminal, err)
	}
	const rowFrames = 4 * 960
	held := out.samples[2*(rowFrames-8)]
	released, after := out.samples[2*(2*rowFrames-8)], out.samples[2*(3*rowFrames-8)]
	if held > -.3 || math.Abs(float64(released+.1)) > .001 || math.Abs(float64(after-released)) > .001 {
		t.Fatalf("held, released, and post-portamento sample levels were %g, %g, %g", held, released, after)
	}
}

func TestITEffectPortamentoUsesTheSpeedBeforeAVolumeColumnPitchSlide(t *testing.T) {
	song := constantInstrumentSong(3)
	song.Speed = 2
	pcm := make([]float64, 8192)
	for i := range pcm {
		pcm[i] = .1 + float64(i)/10000
	}
	sample := &song.Samples[0]
	sample.PCM = audio.Buffer[float64]{pcm}
	sample.Length, sample.LoopEnd, sample.C5Speed = int64(len(pcm)), int64(len(pcm)), 48000
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 9, Note: 48, Command: 7, Param: 1}
	song.Patterns[0][2][0] = it.Cell{Mask: 12, Volume: 116, Command: 7}
	options := it.ReplayOptions{ImpulseTrackerWAV: true}
	combined, err := render(song, 48000, 48000, 113, true, options)
	if err != nil || combined.terminal != "EOF" {
		t.Fatalf("combined slide ended with %s, %v", combined.terminal, err)
	}
	// The column slides up by 16 pitch units and G00 slides down by four.
	// A single F03 slides up by 12. Any difference is integer rounding.
	song.Patterns[0][2][0] = it.Cell{Mask: 8, Command: 6, Param: 3}
	single, err := render(song, 48000, 48000, 1024, true, options)
	if err != nil || single.terminal != "EOF" {
		t.Fatalf("single slide ended with %s, %v", single.terminal, err)
	}
	const frame = 6*960 - 16
	if delta := math.Abs(float64(combined.samples[2*frame] - single.samples[2*frame])); delta > .0002 {
		t.Fatalf("combined slide differs from a 12-unit pitch increase by %g at frame %d", delta, frame)
	}
}

func TestITLinearPortamentoKeepsItsIntegerSlideAmount(t *testing.T) {
	song := constantInstrumentSong(2)
	pcm := make([]float64, 8192)
	for i := range pcm {
		pcm[i] = .1 + float64(i)/10000
	}
	sample := &song.Samples[0]
	sample.PCM = audio.Buffer[float64]{pcm}
	sample.Length, sample.LoopEnd, sample.C5Speed = int64(len(pcm)), int64(len(pcm)), 13344
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 9, Note: 48, Command: 7, Param: 1}
	options := it.ReplayOptions{ImpulseTrackerWAV: true}
	porta, err := render(song, 48000, 48000, 113, true, options)
	if err != nil || porta.terminal != "EOF" {
		t.Fatalf("portamento ended with %s, %v", porta.terminal, err)
	}
	// G01 and E01 slide down by four units per tick, and this note
	// stays well above the portamento target throughout the row.
	song.Patterns[0][1][0] = it.Cell{Mask: 8, Command: 5, Param: 1}
	slide, err := render(song, 48000, 48000, 1024, true, options)
	if err != nil || slide.terminal != "EOF" {
		t.Fatalf("pitch slide ended with %s, %v", slide.terminal, err)
	}
	if !slices.Equal(porta.samples, slide.samples) {
		t.Error("G01 changed the slide step while crossing a linear-period boundary")
	}
}

func TestITVolumeColumnPortamentoStillRunsWhenItSuppressesAScheduledCut(t *testing.T) {
	song := constantInstrumentSong(2)
	clip := make([]float64, 64)
	for i := range clip {
		clip[i] = .5 * math.Sin(2*math.Pi*float64(i)/float64(len(clip)))
	}
	sample := &song.Samples[0]
	sample.PCM = audio.Buffer[float64]{clip}
	sample.Length, sample.LoopEnd, sample.C5Speed = 64, 64, 48000
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 13, Note: 48, Volume: 202, Command: 19, Param: 0xc0}
	options := it.ReplayOptions{ImpulseTrackerWAV: true}
	withCut, err := render(song, 48000, 48000, 113, true, options)
	if err != nil || withCut.terminal != "EOF" {
		t.Fatalf("portamento with a cut ended with %s, %v", withCut.terminal, err)
	}
	song.Patterns[0][1][0] = it.Cell{Mask: 5, Note: 48, Volume: 202}
	withoutCut, err := render(song, 48000, 48000, 1024, true, options)
	if err != nil || withoutCut.terminal != "EOF" {
		t.Fatalf("portamento ended with %s, %v", withoutCut.terminal, err)
	}
	if !slices.Equal(withCut.samples, withoutCut.samples) {
		t.Fatal("the suppressed cut changed playback during portamento")
	}
}

func TestITWAVDriverWrapsPastTheNormalLoopEndAfterTheReleaseTick(t *testing.T) {
	song := constantInstrumentSong(2)
	sample := &song.Samples[0]
	sample.Flags |= 32
	clip := make([]float64, 2048)
	for i := range clip {
		clip[i] = .8
		if i < 4 {
			clip[i] = .2
		}
	}
	sample.Length, sample.SustainStart, sample.SustainEnd = int64(len(clip)), 4, 8
	sample.PCM = audio.Buffer[float64]{clip}
	song.Patterns[0][0][0] = it.Cell{Mask: 3, Note: 60, Instrument: 1}
	song.Patterns[0][1][0] = it.Cell{Mask: 1, Note: 255}
	out, err := render(song, 48000, 48000, 113, true, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil || out.terminal != "EOF" {
		t.Fatalf("sustain replay ended with %s, %v", out.terminal, err)
	}
	const releaseFrame = 4 * 960
	before := out.samples[2*(releaseFrame-144)]
	during, after := out.samples[2*(releaseFrame+144)], out.samples[2*(releaseFrame+960+144)]
	if before > -.3 || math.Abs(float64(during-before)) > .001 || math.Abs(float64(after+.1)) > .001 {
		t.Fatalf("sustain release levels before, during, and after its tick were %g, %g, %g", before, during, after)
	}
}
