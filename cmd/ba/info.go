package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/tag"
)

func inspect(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() != 1 {
		return cli.Exit("usage: ba [info] <filename>", 2)
	}
	file, err := os.Open(cmd.Args().First())
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	header := codec.ReadSourceFormat(file)
	decoder, decodeErr := audio.NewDecoder[int32](ctx, file)
	if decodeErr != nil && header.Codec == "" {
		return fmt.Errorf("inspect %q: %w", file.Name(), decodeErr)
	}
	if decoder != nil {
		defer func() { _ = decoder.Close() }()
	}

	out := cmd.Root().Writer
	metadata, err := inspectMetadata(ctx, file, decoder)
	if header.Codec == "" {
		for _, field := range metadata.SourceTags() {
			switch field.Namespace {
			case "CDDA", "IT", "MOD", "MTM", "S3M", "STM", "XM":
				header.Codec = field.Namespace
			}
		}
	}
	if header.Codec != "" {
		_, _ = fmt.Fprintln(out, "Codec:", header.Codec)
	}
	if header.SampleRateHz > 0 {
		_, _ = fmt.Fprintf(out, "Sample rate: %d Hz\n", header.SampleRateHz)
	}
	if decoder != nil {
		writePCMInfo(out, decoder, header.SampleRateHz)
	}
	writeMetadata(out, metadata)
	if err != nil {
		return fmt.Errorf("inspect metadata for %q: %w", file.Name(), err)
	}
	return nil
}

func inspectMetadata(ctx context.Context, file *os.File, decoder audio.Decoder[int32]) (tag.Metadata, error) {
	if decoder != nil {
		return decoder.Metadata(), nil
	}
	stat, err := file.Stat()
	if err != nil {
		return tag.Metadata{}, err
	}
	metadata, err := codec.ReadMetadata(ctx, file, stat.Size())
	if errors.Is(err, audio.ErrUnsupportedFormat) {
		return metadata, nil
	}
	return metadata, err
}

func writePCMInfo(out io.Writer, decoder audio.Decoder[int32], encodedRate int) {
	pcm := decoder.PCMFormat()
	switch {
	case encodedRate == 0:
		_, _ = fmt.Fprintf(out, "Sample rate: %d Hz\n", pcm.RateHz)
	case pcm.RateHz != encodedRate:
		_, _ = fmt.Fprintf(out, "Decoded sample rate: %d Hz\n", pcm.RateHz)
	}
	_, _ = fmt.Fprintf(out, "Channels: %d %v\n", len(pcm.Layout), pcm.Layout)
	if source, ok := decoder.(audio.DurationSource); ok {
		if duration, known := source.Duration(); known {
			_, _ = fmt.Fprintln(out, "Duration:", duration.Truncate(time.Millisecond))
		}
	}
}

func writeMetadata(out io.Writer, metadata tag.Metadata) {
	for _, field := range metadata.SourceTags() {
		parts := []string{field.Name}
		if field.Namespace != "" {
			parts = append([]string{field.Namespace}, parts...)
		}
		if field.Qualifier != "" {
			parts = append(parts, field.Qualifier)
		}
		for _, value := range field.Values {
			_, _ = fmt.Fprintf(out, "%s: %q\n", strings.Join(parts, "/"), value)
		}
	}
	for _, artwork := range metadata.Artwork() {
		_, _ = fmt.Fprintf(out, "Artwork: %q %q", artwork.MIMEType, artwork.Description)
		if artwork.Size >= 0 {
			_, _ = fmt.Fprintf(out, " (%d bytes)", artwork.Size)
		}
		_, _ = fmt.Fprintln(out)
	}
}
