package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/tag"
)

func infoFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{Name: "json", Usage: "Print inspection results as JSON", Local: true},
		&cli.BoolFlag{Name: "yaml", Usage: "Print inspection results as YAML", Local: true},
	}
}

func inspect(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() != 1 {
		return cli.Exit("usage: ba [info] [--json|--yaml] <filename>", 2)
	}
	asJSON, asYAML := cmd.Bool("json"), cmd.Bool("yaml")
	if asJSON && asYAML {
		return cli.Exit("choose one of --json or --yaml", 2)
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

	metadata, err := inspectMetadata(ctx, file, decoder)
	report := infoReport{
		Codec:        header.Codec,
		SampleRateHz: header.SampleRateHz,
	}
	report.addMetadata(metadata)
	if decoder != nil {
		report.addPCMInfo(decoder)
	}

	if writeErr := report.write(cmd.Root().Writer, asJSON, asYAML); writeErr != nil {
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
