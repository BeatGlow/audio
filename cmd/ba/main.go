// Command ba inspects, transcodes and plays audio files.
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

	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	_ "github.com/BeatGlow/audio/media/sequencer/all"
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
				return inspectFile(ctx, cmd.Reader, cmd.Writer, cmd.Args().First(), false, false, inputSettings{})
			default:
				return cli.Exit("usage: ba <filename>", 2)
			}
		},
		Commands: []*cli.Command{
			{
				Name:        "info",
				Usage:       "Print codec information and metadata",
				Description: "Use - to read the input from standard input.\n\nA length that comes from an estimate, as for a constant bitrate MP3 file without a frame count, is shown as about that length.\n\nWith --midi-bank, MIDI input is rendered with the SoundFont 2 or 3, DLS, SFZ or GUS bank to report the decoded rate and duration.\n\nSID input (PSID and RSID tunes) reports its subtune count and number, chip model, clock and length when known. info does not scan a tune for its length, so a tune without a Songlengths entry shows no length. Use --sid-subtune to inspect another subtune. RSID tunes run on the C64 ROMs, which ba does not ship: pass --sid-roms or set BEATGLOW_SID_ROMS.",
				ArgsUsage:   "<filename>",
				Flags: append([]cli.Flag{
					&cli.BoolFlag{Name: "json", Aliases: []string{"j"}, Usage: "Print inspection results as JSON"},
					&cli.BoolFlag{Name: "yaml", Aliases: []string{"y"}, Usage: "Print inspection results as YAML"},
					bankFlag(),
				}, sidFlags()...),
				Action: inspect,
			},
			{
				Name:      "transcode",
				Usage:     "Convert an audio file",
				ArgsUsage: "<in> <out>",
				Description: "Use - to read the input from standard input.\n\n" +
					"The format is container[/codec], such as flac, ogg/opus or mp4/aac. A container alone writes its default codec.\n" +
					"Without --format, the output extension picks the container.\n\n" +
					"Containers and the codecs they accept:\n   " + transcodeFormatHelp() +
					"\n\nShort names: " + shortNameHelp() + ".\n\n" +
					".aifc defaults to aifc, .opus to ogg/opus, and .oga and .ogg to Vorbis in Ogg.\n" +
					".m4a and .mp4 default to ALAC. Use --format mp4/aac for AAC-LC.\n" +
					".caf defaults to ALAC. Use --format caf/pcm-s24le or another PCM codec for uncompressed CAF.\n" +
					".mka and .mkv default to Matroska PCM. .webm defaults to Opus.\n" +
					".wav and .wave default to WAVE PCM. .dsf defaults to DSD64.\n" +
					"PCM, FLAC, ALAC and TTA keep the source depth. A float source writes float PCM where the container holds it,\n" +
					"else 24-bit samples; a depth the codec lacks becomes the narrowest one that holds it, or the widest.\n" +
					"Use --depth, such as --depth 16 or --depth f32, or name a codec such as wave/pcm-f32le, to choose another.\n\n" +
					"MIDI and RMI input play with a built-in General MIDI bank. Use --midi-bank to render them with a SoundFont 2 or 3, DLS, SFZ or GUS bank.\n" +
					"MIDI renders in float, so it writes float PCM, or 24-bit AIFF, FLAC, ALAC and TTA, and is rounded once to the output depth.\n\n" +
					"SID input (PSID and RSID tunes) transcodes its start subtune, or the one --sid-subtune names. The length comes from the built-in Songlengths database unless --sid-songlengths names another. A tune with no entry, other than one for the FM Sound Expander, is scanned for the point where it falls silent or starts to repeat, and the output ends there, after one pass of a loop without its intro; the scan runs before anything is written. If it finds neither, --duration is needed. --duration ends the output after that time for any input. RSID tunes run on the C64 ROMs, which ba does not ship: pass --sid-roms or set BEATGLOW_SID_ROMS.",
				Flags: append([]cli.Flag{
					&cli.StringFlag{
						Name: "format", Aliases: []string{"f"},
						Usage: "Output format as container[/codec]. Defaults to the output extension.",
					},
					&cli.IntFlag{
						Name:  "sample-rate",
						Usage: "Output PCM sample rate in Hz. Defaults to 48000 for Opus and the source rate for other formats.",
					},
					&cli.StringFlag{
						Name:  "depth",
						Usage: depthHelp,
					},
					&cli.IntFlag{
						Name:  "bitrate",
						Usage: "Bitrate in kb/s for aac and mp3. Defaults to the codec's own default.",
					},
					&cli.FloatFlag{
						Name:  "quality",
						Usage: "Vorbis quality from -1 to 10. Defaults to 3.",
					},
					&cli.IntFlag{
						Name:  "dsd-rate",
						Value: 64,
						Usage: "DSD multiple of 44.1 or 48 kHz for the dsd codec: 64, 128, 256, 512 or 1024.",
					},
					durationFlag("Length of the output, such as 2m30s: the output ends after this time, for any input. Required for a SID tune that has no Songlengths entry and no silence or loop to find."),
					bankFlag(),
				}, sidFlags()...),
				Action: transcode,
			},
			{
				Name:        "play",
				Usage:       "Play an audio file",
				Description: "Use - to read the input from standard input.\n\nMIDI and RMI input play with a built-in General MIDI bank. Use --midi-bank to render them with a SoundFont 2 or 3, DLS, SFZ or GUS bank.\n\nSID input (PSID and RSID tunes) plays its start subtune, or the one --sid-subtune names, and ends where the Songlengths database says. A tune with no entry, other than one for the FM Sound Expander, is scanned in the background and ends at the silence or after one pass of the loop the scan finds, and plays on without end if it finds none. Use --duration to stop after a set time, or Ctrl-C. RSID tunes run on the C64 ROMs, which ba does not ship: pass --sid-roms or set BEATGLOW_SID_ROMS.\n\nWith --midi-in, play a MIDI keyboard live instead of a file, on Linux. Name an ALSA raw MIDI port such as hw:1,0,0, or use list to show the ports. Stop with Ctrl-C.\n\nWith --replaygain track or album, play at the ReplayGain 2.0 level of -18 LUFS from the file's ReplayGain or Opus R128 tags, raised by --replaygain-preamp. The gain never lifts the tagged peak above full scale. A file without a gain tag is measured first, which reads it to the end before playback starts.",
				UsageText: "ba play [--output <id>] [--duration <time>] [--replaygain <off|track|album>] [--replaygain-preamp <dB>] [--midi-bank <file.sf2|file.sf3|file.dls|file.sfz|file.cfg|file.pat>] <filename>\n" +
					"   ba play --output list\n" +
					"   ba play --midi-in <port|list> [--output <id>] [--midi-bank <file.sf2|file.sf3|file.dls|file.sfz|file.cfg|file.pat>] [--midi-latency <duration>]",
				Flags: append([]cli.Flag{
					durationFlag("Playing time, such as 2m30s: playback stops after this time, for any input."),
					&cli.StringFlag{
						Name: "output", Aliases: []string{"o"},
						Usage: "Playback output ID. Defaults to the system output. Use list or '?' to show available outputs.",
					},
					&cli.StringFlag{
						Name:  "midi-in",
						Usage: "Play live MIDI from an ALSA raw MIDI input port, such as hw:1,0,0, instead of a file. Use list or '?' to show the ports.",
					},
					&cli.DurationFlag{
						Name:  "midi-latency",
						Value: liveLatency,
						Usage: "Latency target for --midi-in. Output buffering adds to it.",
					},
					&cli.StringFlag{
						Name:  "replaygain",
						Value: "off",
						Usage: "Apply the ReplayGain of the file: off, track or album. The other level is used when the chosen one is missing.",
					},
					&cli.FloatFlag{
						Name:  "replaygain-preamp",
						Usage: "Gain in dB added to --replaygain, limited so that peaks stay at or below full scale.",
					},
					bankFlag(),
				}, sidFlags()...),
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

// durationFlag returns the --duration flag with the usage text of a command.
func durationFlag(usage string) cli.Flag {
	return &cli.DurationFlag{Name: "duration", Usage: usage}
}
