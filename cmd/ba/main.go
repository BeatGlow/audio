package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/urfave/cli/v3"

	_ "github.com/BeatGlow/audio/codec/all"
	_ "github.com/BeatGlow/audio/tracker/all"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()

	err := newCommand(os.Stdout, os.Stderr).Run(ctx, os.Args)
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(os.Stderr, "ba:", err)
	var exitErr cli.ExitCoder
	switch {
	case errors.Is(err, context.Canceled) && ctx.Err() != nil:
		return 130
	case errors.As(err, &exitErr):
		return exitErr.ExitCode()
	default:
		return 1
	}
}

func newCommand(stdout, stderr io.Writer) *cli.Command {
	app := &cli.Command{
		Name:      "ba",
		Usage:     "Inspect, transcode, and play audio files",
		UsageText: "ba <filename>\n   ba <command> [options] [arguments]",
		Reader:    os.Stdin,
		Writer:    stdout,
		ErrWriter: stderr,
		Action: func(ctx context.Context, cmd *cli.Command) error {
			switch cmd.Args().Len() {
			case 0:
				return cli.ShowRootCommandHelp(cmd)
			case 1:
				return inspectFile(ctx, cmd.Reader, cmd.Writer, cmd.Args().First(), false, false)
			default:
				return cli.Exit("usage: ba <filename>", 2)
			}
		},
		Commands: []*cli.Command{
			{
				Name:        "info",
				Usage:       "Print codec information and metadata",
				Description: "Use - to read the input from standard input.",
				ArgsUsage:   "<filename>",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "json", Aliases: []string{"j"}, Usage: "Print inspection results as JSON"},
					&cli.BoolFlag{Name: "yaml", Aliases: []string{"y"}, Usage: "Print inspection results as YAML"},
				},
				Action: inspect,
			},
			{
				Name:      "transcode",
				Usage:     "Convert an audio file",
				ArgsUsage: "<in> <out>",
				Description: "Use - to read the input from standard input.\n\nOutput formats:\n   " + transcodeFormatNames() +
					"\n\n.ogg defaults to Vorbis. Use --format to choose another Ogg codec.\n" +
					".oga requires an explicit codec.\n" +
					".m4a and .mp4 default to ALAC. Use --format aac-mp4 for AAC-LC.\n" +
					".mka and .mkv default to Matroska PCM. .webm defaults to Opus.\n" +
					".wav and .wave default to WAVE PCM. .aifc defaults to uncompressed AIFF-C. .dsf defaults to DSD64.",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name: "format", Aliases: []string{"f"},
						Usage: "Output format. Defaults to the output extension.",
					},
					&cli.IntFlag{
						Name:  "sample-rate",
						Usage: "Output PCM sample rate in Hz. Defaults to 48000 for Opus and the source rate for other formats.",
					},
				},
				Action: transcode,
			},
			{
				Name:        "play",
				Usage:       "Play an audio file",
				Description: "Use - to read the input from standard input.",
				UsageText: "ba play [--output <id>] <filename>\n" +
					"   ba play --output list",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name: "output", Aliases: []string{"o"},
						Usage: "Playback output ID. Defaults to the system output. Use list or '?' to show available outputs.",
					},
				},
				Action:    play,
				ArgsUsage: "<filename>",
			},
		},
	}
	cmds := append([]*cli.Command{app}, app.Commands...)
	for _, cmd := range cmds {
		cmd.OnUsageError = func(_ context.Context, _ *cli.Command, err error, _ bool) error {
			return cli.Exit(err, 2)
		}
		cmd.ExitErrHandler = func(context.Context, *cli.Command, error) {}
	}
	return app
}

func fileArgs(cmd *cli.Command, count int) error {
	if cmd.Args().Len() != count {
		return cli.Exit(fmt.Sprintf("usage: ba %s %s", cmd.Name, cmd.ArgsUsage), 2)
	}
	return nil
}
