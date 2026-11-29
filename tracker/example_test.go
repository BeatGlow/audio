package tracker_test

import (
	"fmt"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
)

func ExampleNewSongPlayer() {
	check := func(err error) {
		if err != nil {
			panic(err)
		}
	}

	song, err := tracker.NewSong[float64](1, tracker.Timing{
		BPM:         120,
		RowsPerBeat: 4,
		TicksPerRow: 4,
	})
	check(err)
	instrument, err := song.AddInstrument(synth.Sine[float64]{})
	check(err)
	pattern, err := song.AddPattern(2)
	check(err)
	check(song.SetOrder([]tracker.PatternID{pattern}))
	check(song.SetCell(
		pattern,
		0,
		0,
		tracker.Cell{
			Action:     tracker.NoteTrigger,
			Instrument: instrument,
			Key:        69,
			Gain:       new(.2),
		},
	))
	check(song.SetRowTiming(pattern, 1, tracker.Timing{
		BPM:         150,
		RowsPerBeat: 4,
		TicksPerRow: 4,
	}))
	check(song.SetCell(pattern, 1, 0, tracker.Cell{
		Effects: []tracker.EffectSpec{
			tracker.PitchSlide{SemitonesPerTick: .5},
		},
	}))

	format := audio.Format{
		RateHz: 48000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	preview, err := song.PreviewInstrument(instrument, format)
	check(err)
	check(preview.Schedule(synth.TriggerAt(0, synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 440,
	}, .2, 0)))
	_, err = preview.ReadFrames(audio.Buffer[float64]{make([]float64, 240)})
	check(err)

	player, err := tracker.NewSongPlayer(song, format)
	check(err)
	var source audio.Source[float64] = player
	actual, err := player.SeekTime(150 * time.Millisecond)
	check(err)
	buffer := audio.Buffer[float64]{make([]float64, player.PreferredBlockFrames())}
	n, err := source.ReadFrames(buffer)
	check(err)
	fmt.Printf("%s, %d frames, row %d\n", actual, n, player.Position().Row)
	check(player.Restart())
	fmt.Printf("restart row %d\n", player.Position().Row)

	// Output:
	// 150ms, 256 frames, row 1
	// restart row 0
}

// noteReplay triggers one instrument when the player first enters the pattern.
type noteReplay struct{}

func (noteReplay) Reset() error { return nil }

func (noteReplay) StepTick(tick *tracker.TickContext) error {
	if tick.Position() != (tracker.Position{}) {
		return nil
	}
	_, err := tick.StartVoice(
		0,
		1,
		synth.Trigger{
			Pitch: synth.Pitch{
				Kind:  synth.PitchHz,
				Value: 2000,
			},
			Gain: 0.5,
		},
		tracker.CutPrior,
	)
	return err
}

func ExampleReplay() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	player, err := tracker.NewReplayPlayer(format, noteReplay{}, tracker.ReplayConfig[float64]{
		Channels:   1,
		VoiceLimit: 1,
		OrderRows:  []int{1},
		InitialTiming: tracker.TickTiming{
			SecondsPerTick: 0.01,
			TicksPerRow:    1,
		},
		Instruments: map[tracker.InstrumentID]synth.Instrument[float64]{
			1: synth.Sine[float64]{},
		},
	})
	if err != nil {
		panic(err)
	}

	dst := audio.Buffer[float64]{{0, 0}}
	n, err := player.ReadFrames(dst)
	fmt.Println(n, dst[0][1] > 0, err)

	// Output: 2 true <nil>
}

// tickLength is both an immutable effect specification and its runtime effect.
type tickLength int64

func (length tickLength) NewEffect() (tracker.Effect, error) { return length, nil }
func (length tickLength) Apply(tick *tracker.TickContext) error {
	return tick.SetTickFrames(int64(length))
}

// effectReplay applies an effect during the player's tick callback.
type effectReplay struct{ effect tracker.Effect }

func (effectReplay) Reset() error { return nil }
func (r effectReplay) StepTick(tick *tracker.TickContext) error {
	return r.effect.Apply(tick)
}

func ExampleEffect() {
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	player, err := tracker.NewReplayPlayer(
		format,
		effectReplay{effect: tickLength(2)},
		tracker.ReplayConfig[float64]{
			Channels:   1,
			VoiceLimit: 1,
			OrderRows:  []int{1},
			InitialTiming: tracker.TickTiming{
				SecondsPerTick: 0.01,
				TicksPerRow:    1,
			},
		},
	)
	if err != nil {
		panic(err)
	}

	// The effect makes this one-tick replay finish after two frames.
	n, err := player.ReadFrames(audio.Buffer[float64]{{0, 0, 0}})
	fmt.Println(n, err)

	// Output: 2 EOF
}

func ExampleEffectSpec() {
	song, err := tracker.NewSong[float64](1, tracker.Timing{
		BPM:         120,
		RowsPerBeat: 4,
		TicksPerRow: 1,
	})
	if err != nil {
		panic(err)
	}
	pattern, err := song.AddPattern(1)
	if err != nil {
		panic(err)
	}
	if err := song.SetOrder([]tracker.PatternID{pattern}); err != nil {
		panic(err)
	}

	// The player builds a runtime effect from the cell's specification.
	if err := song.SetCell(pattern, 0, 0, tracker.Cell{
		Effects: []tracker.EffectSpec{tickLength(2)},
	}); err != nil {
		panic(err)
	}
	format := audio.Format{
		RateHz: 8000,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	player, err := tracker.NewSongPlayer(song, format)
	if err != nil {
		panic(err)
	}
	n, err := player.ReadFrames(audio.Buffer[float64]{{0, 0, 0}})
	fmt.Println(n, err)

	// Output: 2 EOF
}
