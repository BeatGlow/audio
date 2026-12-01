package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
)

func play(ctx context.Context, cmd *cli.Command) (err error) {
	outputID := cmd.String("output")
	if outputID == "list" || outputID == "?" {
		if cmd.Args().Len() > 1 {
			return fileArgs(cmd, 1)
		}
		return listPlayOutputs(ctx, cmd.Root().Writer)
	}
	if outputID == "" {
		outputID = "default"
	}
	if err := fileArgs(cmd, 1); err != nil {
		return err
	}
	file, err := openAudioInput(ctx, cmd.Root().Reader, cmd.Args().First())
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	decoder, err := audio.NewDecoder[float32](ctx, file)
	if err != nil {
		return fmt.Errorf("decode %q: %w", file.Name(), err)
	}
	defer func() { _ = decoder.Close() }()

	input := decoder.PCMFormat()
	device, err := driver.OpenPlaybackOutput(ctx, outputID, input.RateHz, min(len(input.Layout), 2))
	if err != nil {
		return fmt.Errorf("open playback output %q: %w", outputID, err)
	}
	defer func() {
		err = errors.Join(err, device.Close())
	}()

	output := device.PCMFormat()
	source, err := playbackSource(decoder, output)
	if err != nil {
		return err
	}
	progress := &playbackProgress{
		Playback: device,
		out:      cmd.Root().ErrWriter,
		rate:     output.RateHz,
	}
	if duration, ok := decoder.(audio.DurationSource); ok {
		progress.total, progress.known = duration.Duration()
	}
	mixer, err := audio.NewMixer(progress, source)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(progress.out, "Playing %q\n", file.Name())
	metadata := decoder.Metadata()
	if title := metadata.Title(); title != "" {
		_, _ = fmt.Fprintf(progress.out, "Title: %q\n", title)
	}
	if artists := metadata.Artists(); len(artists) != 0 {
		_, _ = fmt.Fprintf(progress.out, "Artist: %q\n", strings.Join(artists, ", "))
	}
	if album := metadata.Album(); album != "" {
		_, _ = fmt.Fprintf(progress.out, "Album: %q\n", album)
	}
	progress.report(0)
	if err := mixer.Run(ctx); err != nil {
		return fmt.Errorf("play %q: %w", file.Name(), err)
	}
	if err := device.Drain(); err != nil {
		return fmt.Errorf("drain playback output %q: %w", outputID, err)
	}
	if position, ok := audio.TimeAtFrame(progress.frames, progress.rate); ok && position != progress.last {
		progress.report(position)
	}
	return nil
}

func listPlayOutputs(ctx context.Context, out io.Writer) error {
	outputs, err := driver.ListPlaybackOutputs(ctx)
	if err != nil {
		return fmt.Errorf("list playback outputs: %w", err)
	}
	if len(outputs) == 0 {
		_, err := fmt.Fprintln(out, "No playback outputs found.")
		return err
	}

	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.DiscardEmptyColumns)
	for _, output := range outputs {
		name := output.Name
		if output.Default {
			name = strings.TrimSpace(name + " (default)")
		}
		if name != "" {
			name = printableInfoText(name)
		}
		if _, err := fmt.Fprintf(table, "%s\t%s\n", printableInfoText(output.ID), name); err != nil {
			return err
		}
	}
	return table.Flush()
}

func playbackSource(source audio.Source[float32], output audio.Format) (audio.Source[float32], error) {
	input := source.PCMFormat()
	if !slices.Equal(input.Layout, output.Layout) {
		var err error
		gains := [][]float64{{1}}
		if len(output.Layout) == 2 {
			gains = stereoGains(input.Layout)
		}
		source, err = audio.MapChannels(source, output.Layout, gains)
		if err != nil {
			return nil, err
		}
	}
	return audio.ResampleSource(source, output.RateHz)
}

func stereoGains(layout audio.Layout) [][]float64 {
	left, right := make([]float64, len(layout)), make([]float64, len(layout))
	const surround = math.Sqrt2 / 2
	for i, speaker := range layout {
		switch speaker {
		case audio.FrontLeft:
			left[i] = 1
		case audio.FrontRight:
			right[i] = 1
		case audio.BackLeft, audio.SideLeft, audio.FrontLeftOfCenter, audio.TopFrontLeft,
			audio.TopBackLeft, audio.TopSideLeft, audio.WideFrontLeft, audio.BottomFrontLeft:
			left[i] = surround
		case audio.BackRight, audio.SideRight, audio.FrontRightOfCenter, audio.TopFrontRight,
			audio.TopBackRight, audio.TopSideRight, audio.WideFrontRight, audio.BottomFrontRight:
			right[i] = surround
		case audio.Subwoofer, audio.SecondSubwoofer:
		default:
			left[i], right[i] = surround, surround
		}
	}
	var leftSum, rightSum float64
	for i := range layout {
		leftSum += left[i]
		rightSum += right[i]
	}
	scale := max(1, leftSum, rightSum)
	for i := range layout {
		left[i] /= scale
		right[i] /= scale
	}
	return [][]float64{left, right}
}

type playbackProgress struct {
	driver.Playback
	out         io.Writer
	rate        int
	frames      int64
	last, total time.Duration
	known       bool
}

func (p *playbackProgress) WriteFrames(block audio.Buffer[float32]) (int, error) {
	frames, err := p.Playback.WriteFrames(block)
	p.frames += int64(frames)
	if position, ok := audio.TimeAtFrame(p.frames, p.rate); ok && position-p.last >= time.Second {
		p.report(position)
	}
	return frames, err
}

func (p *playbackProgress) report(position time.Duration) {
	p.last = position
	_, _ = fmt.Fprint(p.out, "Playback: ", position.Truncate(time.Millisecond))
	if p.known {
		_, _ = fmt.Fprint(p.out, " / ", p.total.Truncate(time.Millisecond))
	}
	_, _ = fmt.Fprintln(p.out)
}
