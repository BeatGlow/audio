package sequencer

import (
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

type repeatFactory func() (Effect, error)

func (f repeatFactory) NewEffect() (Effect, error) { return f() }

func TestAuthoredRepeatResetFailureReturnsAlreadyRenderedPCM(t *testing.T) {
	failure := errors.New("repeat reset factory failed")
	calls := 0
	collect := repeatFactory(func() (Effect, error) {
		calls++
		if calls == 2 {
			return nil, failure
		}
		return Volume{Gain: .5}.NewEffect()
	})
	format := audio.Format{
		RateHz: 8,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	song, err := NewSong[float64](1, Timing{
		BPM:         120,
		RowsPerBeat: 2,
		TicksPerRow: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	clip, err := synth.NewPCMInstrument[float64](synth.PCMInstrumentConfig[float64]{
		Samples: audio.Buffer[float64]{{1}},
		Format:  format,
		RootHz:  440,
		Loop: &synth.SampleLoop{
			StartFrame: 0,
			EndFrame:   1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := song.AddInstrument(clip)
	if err != nil {
		t.Fatal(err)
	}
	pattern, err := song.AddPattern(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := song.SetOrder([]PatternID{pattern}); err != nil {
		t.Fatal(err)
	}
	if err := song.SetCell(pattern, 0, 0, Cell{
		Action:     NoteTrigger,
		Key:        69,
		Instrument: id,
		Effects:    []EffectSpec{collect},
	}); err != nil {
		t.Fatal(err)
	}

	replay, config, err := compileSong(song, format)
	if err != nil {
		t.Fatal(err)
	}
	config.RepeatCount = 1
	player, err := NewReplayPlayer(format, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	buffer := audio.Buffer[float64]{{-1, -1, -1, -1}}
	n, err := player.ReadFrames(buffer)
	if n != 2 || !errors.Is(err, failure) || !slices.Equal(buffer[0], []float64{.5, .5, -1, -1}) {
		t.Fatalf("repeat reset returned %d frames with %v and PCM %v", n, err, buffer[0])
	}
}
