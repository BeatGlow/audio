package mod_test

import (
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mod"
)

func TestNoiseTrackerKeepsRawPeriodsAndReplacesTheWholeVibratoByte(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	m.Samples[0] = mod.Sample{
		Length: 8, LoopLength: 8, Volume: 64, FineTune: 7,
		PCM: audio.Buffer[float64]{{0, 0, 0, 0, 0.5, 0.5, 0.5, 0.5}},
	}
	m.Patterns[0][0][0] = mod.Cell{Sample: 1, Period: 413, Effect: 4, Param: 0x47}
	m.Patterns[0][0][1] = mod.Cell{Effect: 0xf, Param: 3}
	m.Patterns[0][1][0] = mod.Cell{Effect: 4, Param: 0x03}
	m.Patterns[0][2][0] = mod.Cell{Period: 373, Effect: 3, Param: 64}

	player, trace := traceNoiseTracker(t, m)
	readMODTestFrames(t, player, 9*960)
	// NoiseTracker 2's NormalReplay leaves the last vibrato output on tick
	// zero of a note-less row. Replacing 47 with 03 fixes the phase at 32.
	want := []int{413, 413, 418, 418, 417, 417, 417, 373, 373}
	if got := trace.periods; !slices.Equal(got, want) {
		t.Fatalf("audible NoiseTracker periods = %v, want %v", got, want)
	}
}

func TestNoiseTrackerDxxJumpsToRowZeroAndFxxClampsTheSpeed(t *testing.T) {
	m := &mod.Module{SongLength: 3, Patterns: make([]mod.Pattern, 3)}
	m.Orders[1], m.Orders[2] = 1, 2
	m.Patterns[0][0][0] = mod.Cell{Effect: 0xf, Param: 0xff}
	m.Patterns[0][0][1] = mod.Cell{Effect: 0xd, Param: 0x25}
	m.Patterns[1][0][0] = mod.Cell{Effect: 0xf, Param: 0}

	player, trace := traceNoiseTracker(t, m)
	readMODTestFrames(t, player, 33*960)
	if len(trace.positions) != 33 {
		t.Fatalf("rendered %d ticks, want 33", len(trace.positions))
	}
	want := []sequencer.Position{{Tick: 30}, {Order: 1}, {Order: 1, Row: 1}}
	if got := trace.positions[30:]; !slices.Equal(got, want) {
		t.Fatalf("row flow near D25/F00 = %v, want %v", got, want)
	}
}

func TestNoiseTrackerClearsTheFirstLongwordOfEachSample(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	wave := make([]float64, 64)
	for i := range wave {
		wave[i] = 0.5
	}
	m.Samples[0] = mod.Sample{
		Length: 64, LoopLength: 64, Volume: 64, PCM: audio.Buffer[float64]{wave},
	}
	m.Patterns[0][0][0] = mod.Cell{Sample: 1, Period: 856}

	player, _ := traceNoiseTracker(t, m)
	got := readMODTestFrames(t, player, 300)
	// Each byte lasts roughly 11.6 frames at this period. The first 40
	// frames must be silent even after the initial Paula mixer delay.
	if rms := pcmRMS(got[0][:40]); rms > 0.000001 {
		t.Fatalf("NoiseTracker sample prefix was audible: RMS = %g", rms)
	}
	if rms := pcmRMS(got[0][100:300]); rms < 0.2 {
		t.Fatalf("NoiseTracker sample body was silent: RMS = %g", rms)
	}
	if wave[0] != 0.5 || wave[3] != 0.5 {
		t.Fatal("NoiseTracker replay changed the loaded sample bytes")
	}
}

func TestNoiseTrackerInterpretsAllECommandsAsFilterControl(t *testing.T) {
	m := &mod.Module{SongLength: 1, Patterns: make([]mod.Pattern, 1)}
	wave := make([]float64, 64)
	for i := range wave {
		wave[i] = 0.5 - float64(i%2)
	}
	m.Samples[0] = mod.Sample{
		Length: 64, LoopLength: 64, Volume: 64, PCM: audio.Buffer[float64]{wave},
	}
	m.Patterns[0][0][0] = mod.Cell{Sample: 1, Period: 113}
	m.Patterns[0][0][1] = mod.Cell{Effect: 0xe, Param: 0x20}
	m.Patterns[0][0][2] = mod.Cell{Effect: 0xf, Param: 1}
	m.Patterns[0][1][1] = mod.Cell{Effect: 0xe, Param: 0xe1}

	player, trace := traceNoiseTracker(t, m)
	got := readMODTestFrames(t, player, 1850)
	filtered, bypassed := pcmRMS(got[0][250:850]), pcmRMS(got[0][1250:1850])
	if bypassed < 0.15 || filtered > 0.2*bypassed {
		t.Fatalf("NoiseTracker filter attenuation: on = %g, bypassed = %g", filtered, bypassed)
	}
	if !slices.Equal(trace.periods, []int{113, 113}) {
		t.Fatalf("E commands changed NoiseTracker pitch: %v", trace.periods)
	}
}

type noiseTrace struct {
	*mod.Replay[float64]
	positions []sequencer.Position
	periods   []int
}

func (r *noiseTrace) StepTick(ctx *sequencer.TickContext) error {
	if err := r.Replay.StepTick(ctx); err != nil {
		return err
	}
	r.positions = append(r.positions, ctx.Position())
	r.periods = append(r.periods, r.OutputChannelStates()[0].Period)
	return nil
}

func traceNoiseTracker(t *testing.T, m *mod.Module) (*sequencer.Player[float64], *noiseTrace) {
	t.Helper()
	r, config, err := mod.NewReplay[float64](m, mod.WithPaula(), mod.WithDialect(mod.NoiseTracker))
	if err != nil {
		t.Fatal(err)
	}
	trace := &noiseTrace{Replay: r}
	player, err := sequencer.NewReplayPlayer(audio.Format{
		RateHz:   48000,
		Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
	}, trace, config)
	if err != nil {
		t.Fatal(err)
	}
	return player, trace
}
