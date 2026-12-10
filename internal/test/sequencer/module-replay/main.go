// Command module-replay plays the native tracker fixtures.
package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/authorplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/it"
	"github.com/BeatGlow/audio/media/sequencer/mod"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
	"github.com/BeatGlow/audio/media/sequencer/xm"
)

//go:embed testdata/ode-to-joy.*
var fixtures embed.FS

type fixture struct {
	extension, profile, passage string
	open                        func(audio.Format, []byte) (*sequencer.Player[float32], int, error)
}

var modules = []fixture{
	{
		"mod",
		mod.ProfileName,
		"Paula periods and LRRL channels",
		openModule(mod.Load, newSoftwareMOD),
	},
	{
		"xm",
		xm.ProfileName,
		"low and high keymaps, delta PCM and envelope release",
		openModule(xm.Load, xm.NewReplay[float32]),
	},
	{
		"s3m",
		s3m.ProfileName,
		"skipped order and two different 16-bit PCM planes",
		openModule(s3m.Load, s3m.NewReplay[float32]),
	},
	{
		"it",
		it.ProfileName,
		"packed note reuse and volume-column pan moving left to right",
		openModule(it.Load, it.NewReplay[float32]),
	},
}

func main() {
	out := flag.String("out", "", "write a WAV to this path")
	profile := flag.String("format", "", "play only this fixture: mod, xm, s3m or it")
	nativeOnly := flag.Bool("native-only", false, "skip the earlier-phase Korobeiniki score")
	sample := flag.String("sample", "", "use a mono or stereo audio file for the Korobeiniki PCM lead")
	root := flag.Float64("root-hz", 220, "root frequency in Hertz for -sample")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := demoplay.Run(ctx, *out, func(format audio.Format) (audio.Source[float32], int, error) {
		return arrange(ctx, format, *profile, *nativeOnly, *sample, *root, os.Stdout)
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func arrange(ctx context.Context, format audio.Format, selected string, nativeOnly bool, sample string, root float64, trace io.Writer) (audio.Source[float32], int, error) {
	var parts []audio.Source[float32]
	var frames int
	for _, demo := range modules {
		if selected != "" && selected != demo.extension {
			continue
		}
		data, err := fixtures.ReadFile("testdata/ode-to-joy." + demo.extension)
		if err != nil {
			return nil, 0, err
		}
		player, length, err := demo.open(format, data)
		if err != nil {
			return nil, 0, fmt.Errorf("%s fixture: %w", demo.extension, err)
		}
		if _, err := fmt.Fprintf(
			trace,
			"%s at %.3fs (%s, %d Hz): %s\n",
			demo.extension,
			float64(frames)/float64(format.RateHz),
			demo.profile,
			format.RateHz,
			demo.passage,
		); err != nil {
			return nil, 0, err
		}
		frames += length
		parts = append(parts, player)
	}
	if len(parts) == 0 {
		return nil, 0, fmt.Errorf("unknown fixture %q; use mod, xm, s3m or it", selected)
	}
	if !nativeOnly && selected == "" {
		if _, err := fmt.Fprintf(
			trace,
			"Korobeiniki at %.3fs: FM lead, tracker effects, PCM answer and alternating 808/909-style kicks\n",
			float64(frames)/float64(format.RateHz),
		); err != nil {
			return nil, 0, err
		}
		earlier, length, err := authorplay.Arrange(ctx, format, sample, root, trace)
		if err != nil {
			return nil, 0, err
		}
		frames += length
		parts = append(parts, earlier)
	} else if sample != "" {
		return nil, 0, errors.New("-sample requires the Korobeiniki passage")
	}
	return demoplay.Join(format, parts...), frames, nil
}

func openModule[M, O any, R sequencer.Replay](
	load func(io.Reader) (*M, error),
	replay func(*M, ...O) (R, sequencer.ReplayConfig[float32], error),
) func(audio.Format, []byte) (*sequencer.Player[float32], int, error) {
	return func(format audio.Format, data []byte) (*sequencer.Player[float32], int, error) {
		module, err := load(bytes.NewReader(data))
		if err != nil {
			return nil, 0, err
		}
		native, config, err := replay(module)
		if err != nil {
			return nil, 0, err
		}
		player, err := sequencer.NewReplayPlayer(format, native, config)
		if err != nil {
			return nil, 0, err
		}
		var rows int
		for _, count := range config.OrderRows {
			rows += count
		}
		// The fixtures keep the initial timing throughout.
		duration := float64(rows*config.InitialTiming.TicksPerRow) * config.InitialTiming.SecondsPerTick
		return player, int(math.Round(duration * float64(format.RateHz))), nil
	}
}

// newSoftwareMOD opens a MOD with the software engine and ProTracker rules,
// as [mod.NewReplay] did before the media reader's defaults applied.
func newSoftwareMOD(m *mod.Module, opts ...mod.Option) (*mod.Replay[float32], sequencer.ReplayConfig[float32], error) {
	return mod.NewReplay[float32](m, append([]mod.Option{mod.WithSoftware(), mod.WithDialect(mod.ProTracker)}, opts...)...)
}
