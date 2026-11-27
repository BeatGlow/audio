// Command author-and-play builds and plays an authored tracker score.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/test/internal/authorplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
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
		return authorplay.Arrange(ctx, format, *sample, *root, log)
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}
