// Command author-and-play builds and plays an authored tracker score.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/pcmformat"
	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
)

const (
	previewDuration = 200 * time.Millisecond
	introDuration   = 400 * time.Millisecond
	clickDuration   = 200 * time.Millisecond
	prefixDuration  = previewDuration + introDuration + clickDuration
	songDuration    = 19080 * time.Millisecond
)

func main() {
	out := flag.String("out", "", "write a WAV to this path")
	sample := flag.String("sample", "", "use a mono or stereo audio file for the PCM lead")
	root := flag.Float64("root-hz", 220, "root frequency in Hertz for -sample")
	trace := flag.Bool("trace", false, "show the authored playhead and verify restart")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := demoplay.Run(ctx, *out, func(format audio.PCMFormat) (audio.Source[float32], int, error) {
		var log io.Writer
		if *trace {
			log = os.Stdout
		}
		return arrange(ctx, format, *sample, *root, log)
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func arrange(
	ctx context.Context, format audio.PCMFormat, path string, root float64, log io.Writer,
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
	pitch, err := tracker.KeyToFrequency(69)
	if err != nil {
		return nil, 0, err
	}
	if err := preview.Schedule(synth.TriggerAt(0, synth.Pitch{Kind: synth.PitchHz, Value: pitch}, .3, 0)); err != nil {
		return nil, 0, err
	}
	if err := preview.Schedule(synth.ReleaseAt(int64(at(130*time.Millisecond, format)))); err != nil {
		return nil, 0, err
	}
	intro, err := synth.NewSequencer(format, introDuration,
		synth.Track[float32]{Instrument: bank[leadFM], Notes: []synth.Note{
			{Duration: 145 * time.Millisecond, FrequencyHz: pitch, Gain: .22}, synth.Silence(55 * time.Millisecond),
			{Duration: 140 * time.Millisecond, FrequencyHz: pitch * 1.12, Gain: .19}, synth.Silence(60 * time.Millisecond),
		}},
		synth.Track[float32]{Instrument: bank[bed], Notes: []synth.Note{
			{Duration: 215 * time.Millisecond, FrequencyHz: 98, Gain: .075}, synth.Silence(185 * time.Millisecond),
		}},
	)
	if err != nil {
		return nil, 0, err
	}

	click, err := tracker.NewReplayPlayer(format, previewReplay{}, tracker.ReplayConfig[float32]{
		Channels: 1, VoiceLimit: 1, RepeatCount: 1, OrderRows: []int{1},
		Instruments:   map[tracker.InstrumentID]synth.Instrument[float32]{1: bank[pluck]},
		InitialTiming: tracker.TickTiming{SecondsPerTick: .1, TicksPerRow: 1},
	})
	if err != nil {
		return nil, 0, err
	}

	player, err := tracker.NewSongPlayer(song, format)
	if err != nil {
		return nil, 0, err
	}
	if log != nil {
		name, err := tracker.FormatNoteName(69)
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

func at(duration time.Duration, format audio.PCMFormat) int {
	frames, _ := pcmformat.FrameAt(duration, format.RateHz)
	return int(frames)
}

type previewReplay struct{}

func (previewReplay) Reset() error { return nil }
func (previewReplay) StepTick(ctx *tracker.TickContext) error {
	_, err := ctx.StartVoice(0, 1, synth.Trigger{
		Pitch: synth.Pitch{Kind: synth.PitchHz, Value: 220}, Gain: .17,
	}, tracker.CutPrior)
	return err
}

func showRestart(player *tracker.Player[float32], format audio.PCMFormat, out io.Writer) error {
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
