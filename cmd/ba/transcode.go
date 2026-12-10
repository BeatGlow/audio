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
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/opus"
	"github.com/BeatGlow/audio/media/sequencer/sid"
	"github.com/BeatGlow/audio/tag"
)

func transcode(ctx context.Context, cmd *cli.Command) error {
	if err := fileArgs(cmd, 2); err != nil {
		return err
	}
	input, output := cmd.Args().Get(0), cmd.Args().Get(1)
	target, err := selectOutputFormat(cmd.String("format"), output, cmd.IsSet("format"))
	if err != nil {
		return cli.Exit(err, 2)
	}
	options := codecOptions{
		bitrateKbps: cmd.Int("bitrate"), bitrateSet: cmd.IsSet("bitrate"),
		quality: cmd.Float("quality"), qualitySet: cmd.IsSet("quality"),
		dsdRate: cmd.Int("dsd-rate"), dsdRateSet: cmd.IsSet("dsd-rate"),
	}
	if target.codec == pcmCodec && (options.bitrateSet || options.qualitySet || options.dsdRateSet) {
		return cli.Exit("codec options do not apply to PCM", 2)
	}
	if encoder, ok := lookupEncoder(target.codec); ok {
		if _, err := withOptions(encoder, options); err != nil {
			return cli.Exit(err, 2)
		}
	}
	var depth audio.Encoding
	if cmd.IsSet("depth") {
		if depth, err = parseDepth(cmd.String("depth")); err != nil {
			return cli.Exit(err, 2)
		}
	}
	depthSet := cmd.IsSet("depth")
	if depthSet {
		// Check --depth against the codec before reading the input.
		if _, _, err := resolveDepth(target, depth, true, audio.Encoding{}); err != nil {
			return cli.Exit(err, 2)
		}
	}
	var rate int
	if target.codec == opus.ID {
		rate = 48000
	}
	if cmd.IsSet("sample-rate") {
		rate = cmd.Int("sample-rate")
		if rate <= 0 {
			return cli.Exit("--sample-rate must be positive", 2)
		}
	}
	bank, err := loadBank(ctx, cmd)
	if err != nil {
		return err
	}
	sids, err := sidSettingsFrom(cmd)
	if err != nil {
		return err
	}
	in := inputSettings{bank: bank, sids: sids}
	var readOptions []media.ReaderOption
	if rate != 0 {
		readOptions = append(readOptions, media.WithRateHz(rate))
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
	info, err := media.Probe(ctx, file)
	if err != nil {
		return fmt.Errorf("probe %q: %w", file.Name(), err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind %q: %w", file.Name(), err)
	}
	sidInput := info.Container == sid.Name
	var source audio.Encoding
	if !depthSet {
		if source, err = sourceEncoding(ctx, file, in, rate, readOptions); err != nil {
			return fmt.Errorf("decode %q: %w", file.Name(), err)
		}
	}
	codecID, encoding, err := resolveDepth(target, depth, depthSet, source)
	if err != nil {
		return cli.Exit(err, 2)
	}
	target.codec = codecID
	switch sampleKind(target.codec) {
	case 32:
		return transcodeFile[float32](ctx, file, output, target, encoding, options, readOptions, in, rate, sidInput)
	case 64:
		return transcodeFile[float64](ctx, file, output, target, encoding, options, readOptions, in, rate, sidInput)
	case -1:
		return transcodeFile[uint32](ctx, file, output, target, encoding, options, readOptions, in, rate, sidInput)
	default:
		return transcodeFile[int32](ctx, file, output, target, encoding, options, readOptions, in, rate, sidInput)
	}
}

// sourceEncoding reports the encoding the input decodes or renders to, and
// rewinds the input. A MIDI render with --midi-bank is float.
func sourceEncoding(ctx context.Context, file *audioInputFile, in inputSettings, rate int, options []media.ReaderOption) (audio.Encoding, error) {
	if in.bank != nil {
		return audio.Encoding{Kind: audio.FloatPCM, Bits: 32}, nil
	}
	reader, err := openReader[int32](ctx, file, in, rate, audio.Encoding{}, options...)
	if err != nil {
		return audio.Encoding{}, err
	}
	encoding := reader.PCMFormat().Encoding
	if r, ok := reader.(interface{ SourceEncoding() audio.Encoding }); ok {
		encoding = r.SourceEncoding()
	}
	if err := reader.Close(); err != nil {
		return audio.Encoding{}, err
	}
	_, err = file.Seek(0, io.SeekStart)
	return encoding, err
}

// transcodeFile writes the input as output. A SID input with no --duration
// waits for the length scan when the database has no entry, and fails before
// anything is written when the scan finds no end.
func transcodeFile[T audio.Sample](
	ctx context.Context, input *audioInputFile, output string, target outputFormat, encoding audio.Encoding,
	options codecOptions, readOptions []media.ReaderOption, in inputSettings, rate int, sidInput bool,
) error {
	if encoding.Kind != 0 {
		// A rendered source ends on silence at the output's bit.
		readOptions = append(readOptions, media.WithOutputEncoding(encoding))
	}
	in.sids.scanLength = sidInput && !in.sids.durationSet
	reader, err := openReader[T](ctx, input, in, rate, encoding, readOptions...)
	if err != nil {
		return fmt.Errorf("decode %q: %w", input.Name(), err)
	}
	defer func() { _ = reader.Close() }()
	if in.sids.scanLength && !waitLength(ctx, reader) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if usesFM(reader) {
			return fmt.Errorf("SID tune %q has no known length: it has no Songlengths entry and uses the FM Sound Expander, which the length scan does not follow; pass --duration, such as --duration 2m30s", input.Name())
		}
		return fmt.Errorf("SID tune %q has no known length: it has no Songlengths entry, and the scan found neither silence nor a loop; pass --duration, such as --duration 2m30s", input.Name())
	}

	codec, ok := lookupEncoder(target.codec)
	if !ok {
		return fmt.Errorf("no encoder for codec %q", target.codec)
	}
	if codec, err = withOptions(codec, options); err != nil {
		return cli.Exit(err, 2)
	}

	var source audio.Source[T] = reader
	if encoding.Kind != 0 && encoding != reader.PCMFormat().Encoding {
		source, err = audio.ConvertSource[T](reader, encoding)
		if err != nil {
			return err
		}
	}
	if in.sids.durationSet {
		source = limitFrames(source, in.sids.duration, reader.PCMFormat().RateHz)
	}

	if err := writeTranscode(ctx, output, target.container, codec, source, reader.Metadata()); err != nil {
		return fmt.Errorf("transcode to %q: %w", output, err)
	}
	return nil
}

func writeTranscode[T audio.Sample](
	ctx context.Context, output string, container media.MuxContainer, codec media.EncodeCodec,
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
	if err := encodePCM(ctx, temp, container, codec, source, metadata); err != nil {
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
	ctx context.Context, dst io.Writer, container media.MuxContainer, codec media.EncodeCodec,
	source audio.Source[T], metadata tag.Metadata,
) error {
	pcm := source.PCMFormat()
	encoder, err := media.NewWriter[T](ctx, dst, container, codec, pcm, media.WithMetadata(metadata))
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
