package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/tag"
)

func inspect(ctx context.Context, cmd *cli.Command) error {
	if err := fileArgs(cmd, 1); err != nil {
		return err
	}
	asJSON, asYAML := cmd.Bool("json"), cmd.Bool("yaml")
	if asJSON && asYAML {
		return cli.Exit("choose one of --json or --yaml", 2)
	}
	return inspectFile(ctx, cmd.Root().Reader, cmd.Root().Writer, cmd.Args().First(), asJSON, asYAML)
}

func inspectFile(ctx context.Context, stdin io.Reader, out io.Writer, filename string, asJSON, asYAML bool) error {
	file, err := openAudioInput(ctx, stdin, filename)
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

	metadata, err := inspectMetadata(ctx, file.File, decoder)
	report := infoReport{
		Codec:        header.Codec,
		SampleRateHz: header.SampleRateHz,
	}
	report.addMetadata(metadata)
	if decoder != nil {
		if source, ok := decoder.(audio.RegisteredFormatSource); ok && report.Codec == "" {
			report.Codec = source.RegisteredFormat()
		}
		report.addPCMInfo(decoder)
	}

	if writeErr := report.write(out, asJSON, asYAML); writeErr != nil {
		return fmt.Errorf("write info for %q: %w", file.Name(), writeErr)
	}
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

func (r *infoReport) addPCMInfo(decoder audio.Decoder[int32]) {
	pcm := decoder.PCMFormat()
	switch {
	case r.SampleRateHz == 0:
		r.SampleRateHz = pcm.RateHz
	case pcm.RateHz != r.SampleRateHz:
		r.DecodedSampleRateHz = pcm.RateHz
	}
	r.Channels = len(pcm.Layout)
	r.ChannelLayout = pcm.Layout
	if source, ok := decoder.(audio.DurationSource); ok {
		if duration, known := source.Duration(); known {
			ms := duration.Milliseconds()
			r.DurationMS = &ms
		}
	}
}
