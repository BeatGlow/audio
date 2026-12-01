// Package mp3 registers MP3 decoding and provides an MPEG-1 CBR encoder.
package mp3

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
	_ "github.com/BeatGlow/audio/tag/id3"
)

// CodecName identifies MPEG Audio Layer III.
const CodecName = mp3.CodecName

// ErrCorruptStream indicates invalid or incomplete MP3 audio data.
var ErrCorruptStream = mp3.ErrCorruptStream

func init() {
	audio.Register(audio.Registration{
		Name:        CodecName,
		Probe:       audio.PrefixProbe(4, mp3.IsLayerIIIHeader),
		OpenDecoder: openDecoder,
	})
}

const probeWindow = 64 << 10

func openDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	if cfg.ICYInterval == 0 {
		if seeker, ok := input.(io.ReadSeeker); ok {
			if start, err := seeker.Seek(0, io.SeekCurrent); err == nil {
				return tagdata.OpenPCMFile(ctx, seeker, start, CodecName, openFile, mp3.ReadTags)
			}
		}
	}
	icy, start := tagdata.ICYContinuation(ctx)
	if icy == nil && cfg.ICYInterval > 0 {
		icy = tagdata.NewICYReader(ctx, input, cfg.ICYInterval)
		input = icy
	}
	stream := bufio.NewReaderSize(contextInput{ctx, input}, probeWindow)
	if err := probe(ctx, tagdata.PeekReaderAt{Reader: stream}, probeWindow); err != nil {
		return audio.DecodeBackend{}, err
	}
	counted := &countedInput{Reader: stream, offset: start}
	decoder, err := mp3.Open(ctx, counted)
	if err != nil {
		return audio.DecodeBackend{}, fmt.Errorf("codec: open %s: %w", CodecName, err)
	}
	// Open primes a block. Start metadata publication at the byte boundary
	// before that block, since the caller has yet to receive it.
	metadata := tagdata.NewPlaybackMetadata(tagdata.Result{}, cfg.ICYStationName, icy,
		func() int64 { return counted.offset }, decoder.BufferedInput, start)
	return tagdata.PCMBackend(decoder, CodecName, metadata), nil
}

func openFile(ctx context.Context, file *io.SectionReader) (*mp3.StreamDecoder, error) {
	if err := probe(ctx, file, file.Size()); err != nil {
		return nil, err
	}
	return mp3.Open(ctx, file)
}

func probe(ctx context.Context, input io.ReaderAt, size int64) error {
	rate, err := mp3.Probe(input, size, 0)
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if rate == 0 {
		return audio.ErrUnsupportedFormat
	}
	return nil
}

type contextInput struct {
	ctx context.Context
	io.Reader
}

func (r contextInput) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

type countedInput struct {
	io.Reader
	offset int64
}

func (r *countedInput) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.offset += int64(n)
	return n, err
}
