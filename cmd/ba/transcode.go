package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aiff"
	"github.com/BeatGlow/audio/codec/dsd"
	"github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/tag"
)

func transcode(ctx context.Context, cmd *cli.Command) error {
	if err := fileArgs(cmd, 2); err != nil {
		return err
	}
	input, output := cmd.Args().Get(0), cmd.Args().Get(1)
	encoder, err := transcodeTarget(cmd.String("format"), output, cmd.IsSet("format"))
	if err != nil {
		return cli.Exit(err, 2)
	}
	var options []audio.DecodeOption
	if cmd.IsSet("sample-rate") {
		rate := cmd.Int("sample-rate")
		if rate <= 0 {
			return cli.Exit("--sample-rate must be positive", 2)
		}
		options = append(options, audio.WithSampleRate(rate))
	}
	if _, err := os.Lstat(output); err == nil {
		return fmt.Errorf("output %q: %w", output, fs.ErrExist)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	file, err := os.Open(input)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	decoder, err := audio.NewDecoder[int32](ctx, file, options...)
	if err != nil {
		return fmt.Errorf("decode %q: %w", input, err)
	}
	defer func() { _ = decoder.Close() }()

	var source audio.Source[int32] = decoder
	encoding := source.PCMFormat().Encoding
	switch encoder.(type) {
	case wave.PCM:
		encoding.Bits = max(16, (encoding.Bits+7)/8*8)
	case aiff.PCM:
		encoding.Bits = (encoding.Bits + 7) / 8 * 8
	}
	source, err = audio.ConvertSource[int32](source, encoding)
	if err != nil {
		return err
	}

	if err := writeTranscode(ctx, output, encoder, source, decoder.Metadata()); err != nil {
		return fmt.Errorf("transcode to %q: %w", output, err)
	}
	return nil
}

func transcodeTarget(format, output string, explicit bool) (audio.EncoderSpec, error) {
	if !explicit {
		// These are file extension defaults. A format with multiple encoders
		// can have a single default here, with the other encoders available
		// by name through --format.
		ext := strings.ToLower(filepath.Ext(output))
		switch ext {
		case ".wav", ".wave":
			format = "wav"
		case ".aif", ".aiff":
			format = "aiff"
		case ".dsf":
			format = "dsd64"
		case "":
			return nil, errors.New("specify an output extension or use --format")
		default:
			return nil, fmt.Errorf("cannot infer an output format from %q. Use --format", ext)
		}
	}

	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")) {
	case "wav", "wave":
		return wave.PCM{}, nil
	case "aif", "aiff":
		return aiff.PCM{}, nil
	case "dsf", "dsd64":
		return dsd.DSD64{}, nil
	case "dsd128":
		return dsd.DSD128{}, nil
	case "dsd256":
		return dsd.DSD256{}, nil
	case "dsd512":
		return dsd.DSD512{}, nil
	case "dsd1024":
		return dsd.DSD1024{}, nil
	default:
		return nil, fmt.Errorf("unsupported output format %q", format)
	}
}

func writeTranscode(
	ctx context.Context, output string, spec audio.EncoderSpec,
	source audio.Source[int32], metadata tag.Metadata,
) error {
	// Finalize a sibling file before publishing it. Linking also protects an
	// output created by another process while the encode is in progress.
	temp, err := os.CreateTemp(filepath.Dir(output), ".ba-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	defer func() { _ = temp.Close() }()
	if err := encodePCM(ctx, temp, spec, source, metadata); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Link(temp.Name(), output)
}

func encodePCM(
	ctx context.Context, dst io.Writer, spec audio.EncoderSpec,
	source audio.Source[int32], metadata tag.Metadata,
) error {
	pcm := source.PCMFormat()
	encoder, err := audio.NewEncoder[int32](ctx, dst, spec, pcm, audio.WithEncodeMetadata(metadata))
	if err != nil {
		return err
	}
	defer func() { _ = encoder.Abort() }()

	const frames = 4096
	channels := len(pcm.Layout)
	block := audio.BufferPlanes(make([][]int32, channels), make([]int32, channels*frames), frames, frames)
	view := make(audio.Buffer[int32], channels)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := source.ReadFrames(block)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		for offset := 0; offset < n; {
			for ch, plane := range block {
				view[ch] = plane[offset:n:n]
			}
			written, err := encoder.WriteFrames(view)
			if err != nil {
				return err
			}
			offset += written
		}
		if readErr != nil {
			return encoder.Close()
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
}
