package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

func transcode(ctx context.Context, cmd *cli.Command) error {
	if err := fileArgs(cmd, 2); err != nil {
		return err
	}
	input, output := cmd.Args().Get(0), cmd.Args().Get(1)
	target, err := selectTranscodeFormat(cmd.String("format"), output, cmd.IsSet("format"))
	if err != nil {
		return cli.Exit(err, 2)
	}
	rate := target.defaultRate
	if cmd.IsSet("sample-rate") {
		rate = cmd.Int("sample-rate")
		if rate <= 0 {
			return cli.Exit("--sample-rate must be positive", 2)
		}
	}
	var options []audio.DecodeOption
	if rate != 0 {
		options = append(options, audio.WithSampleRate(rate))
	}
	if _, err := os.Lstat(output); err == nil {
		return fmt.Errorf("output %q: %w", output, fs.ErrExist)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	file, err := openAudioInput(ctx, cmd.Root().Reader, input)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	switch target.encoding {
	case float32PCM:
		return transcodeFile[float32](ctx, file, output, target, options)
	case float64PCM:
		return transcodeFile[float64](ctx, file, output, target, options)
	default:
		return transcodeFile[int32](ctx, file, output, target, options)
	}
}

func transcodeFile[T audio.Sample](
	ctx context.Context, input *audioInputFile, output string, target transcodeFormat, options []audio.DecodeOption,
) error {
	decoder, err := audio.NewDecoder[T](ctx, input, options...)
	if err != nil {
		return fmt.Errorf("decode %q: %w", input.Name(), err)
	}
	defer func() { _ = decoder.Close() }()

	var source audio.Source[T] = decoder
	encoding := decoder.PCMFormat().Encoding
	requested := target.encoding
	if requested.Kind == 0 {
		requested = encoding
		requested.Bits = max(requested.Bits, target.minBits)
		for _, depth := range target.pcmDepths {
			if depth >= requested.Bits {
				requested.Bits = depth
				break
			}
		}
	}
	if requested != encoding {
		source, err = audio.ConvertSource[T](decoder, requested)
		if err != nil {
			return err
		}
	}

	if err := writeTranscode(ctx, output, target.encoder, source, decoder.Metadata()); err != nil {
		return fmt.Errorf("transcode to %q: %w", output, err)
	}
	return nil
}

func writeTranscode[T audio.Sample](
	ctx context.Context, output string, spec audio.EncoderSpec,
	source audio.Source[T], metadata tag.Metadata,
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

func encodePCM[T audio.Sample](
	ctx context.Context, dst io.Writer, spec audio.EncoderSpec,
	source audio.Source[T], metadata tag.Metadata,
) error {
	pcm := source.PCMFormat()
	encoder, err := audio.NewEncoder[T](ctx, dst, spec, pcm, audio.WithEncodeMetadata(metadata))
	if err != nil {
		return err
	}
	defer func() { _ = encoder.Abort() }()

	const frames = 4096
	channels := len(pcm.Layout)
	block := audio.BufferPlanes(make([][]T, channels), make([]T, channels*frames), frames, frames)
	view := make(audio.Buffer[T], channels)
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
