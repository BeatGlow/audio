// Package authorplay builds the Korobeiniki demo score.
package authorplay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

const (
	previewDuration = 200 * time.Millisecond
	introDuration   = 400 * time.Millisecond
	clickDuration   = 200 * time.Millisecond
	prefixDuration  = previewDuration + introDuration + clickDuration
	songDuration    = 19080 * time.Millisecond
)

// Arrange prepares the preview, sequencer prelude, and authored song.
func Arrange(
	ctx context.Context, format audio.Format, path string, root float64, log io.Writer,
) (audio.Source[float32], int, error) {
	bank, err := makeBank(ctx, path, root)
	if err != nil {
		return nil, 0, err
	}
	song, ids, err := compose(bank)
	if err != nil {
		return nil, 0, err
	}

	preview, err := song.PreviewInstrument(ids[pluck], format)
	if err != nil {
		return nil, 0, err
	}
	pitch, err := sequencer.KeyToFrequency(69)
	if err != nil {
		return nil, 0, err
	}
	if err := preview.Schedule(synth.TriggerAt(0, synth.Pitch{
		Kind:  synth.PitchHz,
		Value: pitch,
	}, .3, 0)); err != nil {
		return nil, 0, err
	}
	if err := preview.Schedule(synth.ReleaseAt(int64(at(130*time.Millisecond, format)))); err != nil {
		return nil, 0, err
	}
	intro, err := synth.NewScore(format, introDuration,
		synth.Track[float32]{
			Instrument: bank[leadFM],
			Notes: []synth.Note{
				{
					Duration:    145 * time.Millisecond,
					FrequencyHz: pitch,
					Gain:        .22,
				}, synth.Silence(55 * time.Millisecond),
				{
					Duration:    140 * time.Millisecond,
					FrequencyHz: pitch * 1.12,
					Gain:        .19,
				}, synth.Silence(60 * time.Millisecond),
			},
		},
		synth.Track[float32]{
			Instrument: bank[bed],
			Notes: []synth.Note{
				{
					Duration:    215 * time.Millisecond,
					FrequencyHz: 98,
					Gain:        .075,
				}, synth.Silence(185 * time.Millisecond),
			},
		},
	)
	if err != nil {
		return nil, 0, err
	}

	click, err := sequencer.NewReplayPlayer(format, previewReplay{}, sequencer.ReplayConfig[float32]{
		Channels:    1,
		VoiceLimit:  1,
		RepeatCount: 1,
		OrderRows:   []int{1},
		Instruments: map[sequencer.InstrumentID]synth.Instrument[float32]{1: bank[pluck]},
		InitialTiming: sequencer.TickTiming{
			SecondsPerTick: .1,
			TicksPerRow:    1,
		},
	})
	if err != nil {
		return nil, 0, err
	}

	player, err := sequencer.NewSongPlayer(song, format)
	if err != nil {
		return nil, 0, err
	}
	if log != nil {
		name, err := sequencer.FormatNoteName(69)
		if err != nil {
			return nil, 0, err
		}
		if _, err := fmt.Fprintf(log, "preview %s at %.0f Hz\n", name, pitch); err != nil {
			return nil, 0, err
		}
		if err := showRestart(player, format, log); err != nil {
			return nil, 0, err
		}
	}
	return demoplay.Join(format, demoplay.Bounded(preview, at(previewDuration, format)), intro, click, player),
		at(prefixDuration+songDuration, format), nil
}

func at(duration time.Duration, format audio.Format) int {
	frames, _ := audio.FrameAt(duration, format.RateHz)
	return int(frames)
}

type previewReplay struct{}

func (previewReplay) Reset() error { return nil }
func (previewReplay) StepTick(ctx *sequencer.TickContext) error {
	_, err := ctx.StartVoice(0, 1, synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchHz,
			Value: 220,
		},
		Gain: .17,
	}, sequencer.CutPrior)
	return err
}

func showRestart(player *sequencer.Player[float32], format audio.Format, out io.Writer) error {
	frames := at(360*time.Millisecond, format)
	a, b := make(audio.Buffer[float32], len(format.Layout)), make(audio.Buffer[float32], len(format.Layout))
	for i := range a {
		a[i], b[i] = make([]float32, frames), make([]float32, frames)
	}
	if n, err := player.ReadFrames(a); n != frames || err != nil {
		return fmt.Errorf("read score before restart: %d frames, %v", n, err)
	}
	before := player.Position()
	if err := player.Restart(); err != nil {
		return err
	}
	after := player.Position()
	if n, err := player.ReadFrames(b); n != frames || err != nil {
		return fmt.Errorf("read score after restart: %d frames, %v", n, err)
	}
	for i := range a {
		if !slices.Equal(a[i], b[i]) {
			return errors.New("restart changed the opening PCM")
		}
	}
	if _, err := fmt.Fprintf(out, "position %+v; restart %+v; opening PCM matches\n", before, after); err != nil {
		return err
	}
	return player.Restart()
}
