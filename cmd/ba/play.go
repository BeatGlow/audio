package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
)

func play(ctx context.Context, cmd *cli.Command) (err error) {
	if err := fileArgs(cmd, 1); err != nil {
		return err
	}
	file, err := os.Open(cmd.Args().First())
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
	device, err := driver.OpenPlayback(ctx, input.RateHz, min(len(input.Layout), 2))
	if err != nil {
		return fmt.Errorf("open default output: %w", err)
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
		return fmt.Errorf("drain default output: %w", err)
	}
	if position, ok := audio.TimeAtFrame(progress.frames, progress.rate); ok && position != progress.last {
		progress.report(position)
	}
	return nil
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
