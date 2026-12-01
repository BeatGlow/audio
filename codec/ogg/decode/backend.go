package decode

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// OpenDecoder opens an Ogg source using the payload codecs in the current
// registry snapshot.
func OpenDecoder(ctx context.Context, source io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	if cfg.ICYInterval == 0 {
		if seeker, ok := source.(io.ReadSeeker); ok {
			if start, err := seeker.Seek(0, io.SeekCurrent); err == nil {
				return openFile(ctx, seeker, start, cfg)
			}
		}
	}
	icy, start := tagdata.ICYContinuation(ctx)
	if icy == nil && cfg.ICYInterval > 0 {
		icy = tagdata.NewICYReader(ctx, source, cfg.ICYInterval)
		source = icy
	}
	input := &streamInput{ctx: ctx, source: source, offset: start}
	decoder, format, err := Open(ctx, input, cfg.FormatRegistered)
	if err != nil {
		return audio.DecodeBackend{}, openError(format, err)
	}
	metadata := tagdata.NewPlaybackMetadata(decoder.MetadataTags(), cfg.ICYStationName, icy,
		func() int64 { return input.offset }, decoder.BufferedInput, input.offset-int64(decoder.BufferedInput()))
	return pcmBackend(decoder, format, metadata)
}

func openFile(ctx context.Context, source io.ReadSeeker, start int64, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	end, err := source.Seek(0, io.SeekEnd)
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	if _, err := source.Seek(start, io.SeekStart); err != nil {
		return audio.DecodeBackend{}, err
	}
	if start < 0 || end < start {
		return audio.DecodeBackend{}, io.ErrUnexpectedEOF
	}
	input := io.NewSectionReader(tagdata.WithReadContext(ctx, tagdata.ReaderAt(source)), start, end-start)
	decoder, format, err := Open(ctx, input, cfg.FormatRegistered)
	if err != nil {
		return audio.DecodeBackend{}, openError(format, err)
	}
	if err := ctx.Err(); err != nil {
		return audio.DecodeBackend{}, errors.Join(err, decoder.Close())
	}
	metadata := tagdata.NewPlaybackMetadata(decoder.MetadataTags(), "", nil, nil, nil, 0)
	return pcmBackend(decoder, format, metadata)
}

func pcmBackend(decoder Decoder, format string, metadata *tagdata.PlaybackMetadata) (audio.DecodeBackend, error) {
	switch decoder := decoder.(type) {
	case interface {
		Decoder
		NextBlock() (audio.Buffer[int32], error)
	}:
		return tagdata.PCMBackend(decoder, format, metadata), nil
	case interface {
		Decoder
		NextBlock() (audio.Buffer[float32], error)
	}:
		return tagdata.PCMBackend(decoder, format, metadata), nil
	default:
		return audio.DecodeBackend{}, errors.Join(audio.ErrUnsupportedFormat, decoder.Close())
	}
}

func openError(format string, err error) error {
	switch err {
	case io.EOF, io.ErrClosedPipe, context.Canceled, context.DeadlineExceeded:
		return err
	default:
		return fmt.Errorf("codec: open %s: %w", format, err)
	}
}

type streamInput struct {
	ctx    context.Context
	source io.Reader
	offset int64
}

func (r *streamInput) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.source.Read(p)
	r.offset += int64(n)
	return n, err
}
