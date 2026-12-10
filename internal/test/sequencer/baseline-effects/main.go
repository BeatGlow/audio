// Command baseline-effects plays authored tracker modules.
package main

import (
	"bytes"
	"context"
	"embed"
	"flag"
	"fmt"
	"io"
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

//go:embed testdata/*.mod testdata/*.xm testdata/*.s3m testdata/*.it
var songs embed.FS

type excerpt struct {
	format, file, title, artist, profile string
	seconds                              int
	gain                                 float64
	markers                              []marker
	open                                 func(audio.Format, []byte, float64, []marker, io.Writer) (*sequencer.Player[float32], error)
}

type marker struct {
	order, row  int
	description string
}

var playlist = []excerpt{
	{
		"mod",
		"k0w-rsnd.mod",
		"robotsound",
		"k0wax",
		mod.ProfileName,
		18,
		.50,
		[]marker{{
			1,
			11,
			"volume slide A0A, channel 1",
		}, {
			1,
			63,
			"pitch slide down 204, channel 4",
		}},
		opener(mod.Load, newSoftwareMOD),
	},
	{
		"xm",
		"tgm-tiny_fm.xm",
		"Tiny FM Tune",
		"The Goofy-Mouse",
		xm.ProfileName,
		16,
		.29,
		[]marker{{
			0,
			0,
			"set speed F05, channel 2",
		}, {
			0,
			22,
			"sample offset 902, channel 2",
		}, {
			0,
			45,
			"set volume C11, channel 9",
		}},
		opener(xm.Load, xm.NewReplay[float32]),
	},
	{
		"s3m",
		"rm-hip_-_ohne_titel.s3m",
		"Ohne Titel",
		"RepellantMold and vf_hip",
		s3m.ProfileName,
		18,
		.35,
		[]marker{{
			0,
			0,
			"set speed A04, channel 1",
		}, {
			0,
			8,
			"volume slide D08, channel 1",
		},
			{
				1,
				60,
				"pitch slide up F0F, channel 1",
			}, {
				1,
				62,
				"pitch slide down E0F, channel 1",
			}},
		opener(s3m.Load, s3m.NewReplay[float32]),
	},
	{
		"it",
		"dmcjingl.it",
		"Jingle Bells",
		"DrMcCoy",
		it.ProfileName,
		32,
		.30,
		[]marker{{
			0,
			0,
			"set speed A09, channel 1",
		}, {
			0,
			15,
			"pattern break C00, channel 1",
		}, {
			2,
			60,
			"pitch slide down E09, channel 1",
		}},
		opener(it.Load, it.NewReplay[float32]),
	},
}

func main() {
	wav := flag.String("out", "", "write a WAV file")
	profile := flag.String("format", "", "play one format (mod, xm, s3m, it)")
	nativeOnly := flag.Bool("native-only", false, "play the module excerpts")
	sample := flag.String("sample", "", "use a file-backed PCM lead in Korobeiniki")
	root := flag.Float64("root-hz", 220, "root frequency in hertz for -sample")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := demoplay.Run(ctx, *wav, func(format audio.Format) (audio.Source[float32], int, error) {
		return arrange(ctx, format, *profile, *nativeOnly, *sample, *root, os.Stdout)
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func arrange(ctx context.Context, format audio.Format, selected string, nativeOnly bool, sample string, root float64, trace io.Writer) (audio.Source[float32], int, error) {
	var sources []audio.Source[float32]
	frames := 0
	for _, entry := range playlist {
		if selected != "" && selected != entry.format {
			continue
		}
		data, err := songs.ReadFile("testdata/" + entry.file)
		if err != nil {
			return nil, 0, err
		}
		player, err := entry.open(format, data, entry.gain, entry.markers, trace)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", entry.title, err)
		}
		if _, err := fmt.Fprintf(
			trace,
			"%6.2fs  %s by %s (%s)\n",
			float64(frames)/float64(format.RateHz),
			entry.title,
			entry.artist,
			entry.profile,
		); err != nil {
			return nil, 0, err
		}
		length := entry.seconds * format.RateHz
		sources = append(sources, demoplay.Bounded(player, length))
		frames += length
	}
	if len(sources) == 0 {
		return nil, 0, fmt.Errorf("unknown tracker format %q", selected)
	}
	if !nativeOnly && selected == "" {
		if _, err := fmt.Fprintf(
			trace,
			"%6.2fs  Korobeiniki (FM, pitched PCM, 808-style and 909-style kicks)\n",
			float64(frames)/float64(format.RateHz),
		); err != nil {
			return nil, 0, err
		}
		source, length, err := authorplay.Arrange(ctx, format, sample, root, trace)
		if err != nil {
			return nil, 0, err
		}
		sources = append(sources, source)
		frames += length
	}
	return demoplay.Join(format, sources...), frames, nil
}

func opener[M, O any, R sequencer.Replay](load func(io.Reader) (*M, error), newReplay func(*M, ...O) (R, sequencer.ReplayConfig[float32], error)) func(audio.Format, []byte, float64, []marker, io.Writer) (*sequencer.Player[float32], error) {
	return func(format audio.Format, data []byte, gain float64, markers []marker, trace io.Writer) (*sequencer.Player[float32], error) {
		module, err := load(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		replay, config, err := newReplay(module)
		if err != nil {
			return nil, err
		}
		config.MixGain = gain
		return sequencer.NewReplayPlayer(
			format,
			&markedReplay{
				Replay:  replay,
				markers: markers,
				trace:   trace,
			},
			config,
		)
	}
}

type markedReplay struct {
	sequencer.Replay
	markers []marker
	trace   io.Writer
}

func (r *markedReplay) StepTick(ctx *sequencer.TickContext) error {
	if err := r.Replay.StepTick(ctx); err != nil {
		return err
	}
	pos := ctx.Position()
	if pos.Tick != 0 {
		return nil
	}
	for _, mark := range r.markers {
		if mark.order == pos.Order && mark.row == pos.Row {
			if _, err := fmt.Fprintf(r.trace, "  +%.3fs order %d row %d  %s\n",
				float64(ctx.Frame())/float64(ctx.RateHz()), pos.Order, pos.Row, mark.description); err != nil {
				return err
			}
		}
	}
	return nil
}

// newSoftwareMOD opens a MOD with the software engine and ProTracker rules,
// as [mod.NewReplay] did before the media reader's defaults applied.
func newSoftwareMOD(m *mod.Module, opts ...mod.Option) (*mod.Replay[float32], sequencer.ReplayConfig[float32], error) {
	return mod.NewReplay[float32](m, append([]mod.Option{mod.WithSoftware(), mod.WithDialect(mod.ProTracker)}, opts...)...)
}
