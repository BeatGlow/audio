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
		UsageText: "ba [--json|--yaml] <filename>\n   ba <command> [options] [arguments]",
		Writer:    stdout,
		ErrWriter: stderr,
		Flags:     infoFlags(),
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() == 0 {
				return cli.ShowRootCommandHelp(cmd)
			}
			return inspect(ctx, cmd)
		},
		Commands: []*cli.Command{
			{
				Name:      "info",
				Usage:     "Print codec information and metadata",
				ArgsUsage: "<filename>",
				Flags:     infoFlags(),
				Action:    inspect,
			},
			{
				Name:      "transcode",
				Usage:     "Convert an audio file",
				ArgsUsage: "<in> <out>",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name: "format", Aliases: []string{"f"},
						Usage: "Output format. Defaults to the output extension. " +
							"Formats: wav, aiff, dsf (DSD64), dsd128, dsd256, dsd512, dsd1024.",
					},
					&cli.IntFlag{
						Name:  "sample-rate",
						Usage: "Output PCM sample rate in Hz. Defaults to the source rate.",
					},
				},
				Action: transcode,
			},
			{
				Name:      "play",
				Usage:     "Play an audio file through the default output",
				ArgsUsage: "<filename>",
				Action:    play,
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
