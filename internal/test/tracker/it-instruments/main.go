// Command it-instruments renders the ranked IT excerpt and companion demos.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/test/internal/authorplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/it"
)

type clip struct {
	path, description string
	start, length     time.Duration
	gain              float64
}

var fixtures = []clip{
	{path: "LoopBreak.it", description: "order and pattern flow", length: 3200 * time.Millisecond},
	{path: "GlobalVolume-Macro.it", description: "global volume and macro state", length: 3200 * time.Millisecond},
	{path: "VibratoDouble.it", description: "combined vibrato", length: 3200 * time.Millisecond},
	{path: "JxxTicks.it", description: "arpeggio across ticks", length: 3200 * time.Millisecond},
	{path: "DoubleSlide.it", description: "effect-column and volume-column pitch slides", length: 3200 * time.Millisecond},
	{path: "OffsetWithInstr.it", description: "sample offset with an instrument change", length: 1170 * time.Millisecond},
	{path: "PatternDelaysRetrig.it", description: "pattern delay and retrigger", length: 3200 * time.Millisecond},
	{path: "CarryNNA.it", description: "new note actions and envelope carry", length: 3200 * time.Millisecond},
	{path: "SampleSustainAfterPortaInstrMode.it", description: "sample sustain through portamento and release", length: 6800 * time.Millisecond},
	{path: "SmpInsPanSurround.it", description: "sample and instrument pan, surround", length: 2810 * time.Millisecond},
	{path: "ZxxSecrets.it", description: "PCM filter macros", length: 3200 * time.Millisecond},
	{path: "beatglow-effects-new.it", description: "tremor, channel volume slides, and high sample offsets", length: 1920 * time.Millisecond},
	{path: "beatglow-effects-old.it", description: "the same effects in old-effects mode", length: 1920 * time.Millisecond},
}

var errUsage = errors.New("invalid command line")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	switch {
	case err == nil || errors.Is(err, flag.ErrHelp):
		return
	case errors.Is(err, errUsage):
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	case errors.Is(err, context.Canceled):
		os.Exit(130)
	default:
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, report, diagnostics io.Writer) error {
	flags := flag.NewFlagSet("it-instruments", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	module := flags.String("module", "", "path to the number-one Mod Archive IT module")
	suite := flags.String("fixtures", "", "directory containing the pinned IT fixtures")
	authored := flags.Bool("with-korobeiniki", false, "append the earlier synth and tracker arrangement")
	out := flags.String("out", "", "write a stereo WAV file to this path")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return errUsage
	}
	if flags.NArg() != 0 || (*module == "" && *suite == "" && !*authored) {
		return fmt.Errorf("%w: select -module, -fixtures, or -with-korobeiniki", errUsage)
	}
	var clips []clip
	if *module != "" {
		clips = append(clips, clip{path: *module, description: "ranked IT excerpt", start: 84 * time.Second, length: 24 * time.Second, gain: .9})
	}
	if *suite != "" {
		for _, entry := range fixtures {
			entry.path = filepath.Join(*suite, entry.path)
			entry.gain = .45
			clips = append(clips, entry)
		}
	}
	return demoplay.Run(ctx, *out, func(format audio.PCMFormat) (audio.Source[float32], int, error) {
		var parts []audio.Source[float32]
		total := 0
		for _, entry := range clips {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			source, frames, err := openClip(format, entry)
			if err != nil {
				return nil, 0, fmt.Errorf("%s: %w", filepath.Base(entry.path), err)
			}
			if _, err := fmt.Fprintf(report, "%6.2fs  %s (%s)\n", float64(total)/float64(format.RateHz), filepath.Base(entry.path), entry.description); err != nil {
				return nil, 0, err
			}
			parts = append(parts, source)
			total += frames
		}
		if *authored {
			if _, err := fmt.Fprintf(report, "%6.2fs  Korobeiniki (earlier synth and tracker coverage)\n", float64(total)/float64(format.RateHz)); err != nil {
				return nil, 0, err
			}
			source, frames, err := authorplay.Arrange(ctx, format, "", 220, report)
			if err != nil {
				return nil, 0, err
			}
			parts = append(parts, source)
			total += frames
		}
		return demoplay.Join(format, parts...), total, nil
	})
}

func openClip(format audio.PCMFormat, entry clip) (audio.Source[float32], int, error) {
	raw, err := os.ReadFile(entry.path)
	if err != nil {
		return nil, 0, err
	}
	module, err := it.Parse(raw)
	if err != nil {
		return nil, 0, err
	}
	replay, config, err := it.NewReplayWithOptions[float32](module, it.ReplayOptions{ImpulseTrackerWAV: true})
	if err != nil {
		return nil, 0, err
	}
	config.MixGain = entry.gain
	player, err := tracker.NewReplayPlayer(format, replay, config)
	if err != nil {
		return nil, 0, err
	}
	if entry.start != 0 {
		at, err := player.SeekTime(entry.start)
		if err != nil {
			return nil, 0, err
		}
		if at != entry.start {
			return nil, 0, fmt.Errorf("seek reached %s instead of %s", at, entry.start)
		}
	}
	frames := int(entry.length * time.Duration(format.RateHz) / time.Second)
	return &fadedClip{
		Source: demoplay.Bounded(player, frames), length: frames,
		fadeIn: max(1, format.RateHz/100), fadeOut: max(1, format.RateHz/25),
	}, frames, nil
}

type fadedClip struct {
	audio.Source[float32]
	length, frame, fadeIn, fadeOut int
}

func (s *fadedClip) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	n, err := s.Source.ReadFrames(dst)
	for i := range n {
		at := s.frame + i
		gain := min(1, float32(at)/float32(s.fadeIn), float32(s.length-at-1)/float32(s.fadeOut))
		for _, plane := range dst {
			plane[i] *= gain
		}
	}
	s.frame += n
	return n, err
}
