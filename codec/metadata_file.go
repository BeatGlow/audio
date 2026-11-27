package codec

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/codec/flac"
	"github.com/BeatGlow/audio/codec/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// ReadMetadata reads tags and artwork descriptors without decoding PCM or
// changing the file position. The source remains caller-owned. Keep it open
// for any artwork readers obtained from the result.
func ReadMetadata(ctx context.Context, src io.ReaderAt, size int64) (Metadata, error) {
	if err := ctx.Err(); err != nil {
		return Metadata{}, err
	}
	if src == nil || size < 0 {
		return Metadata{}, ErrUnsupportedFormat
	}
	source := tagdata.WithReadContext(ctx, io.NewSectionReader(src, 0, size))
	var prefix [4]byte
	if _, err := source.ReadAt(prefix[:], 0); err != nil {
		return Metadata{}, err
	}
	var result tagdata.Result
	var err error
	switch {
	case string(prefix[:]) == "fLaC":
		result, err = flac.ReadTags(source, size)
	case string(prefix[:3]) == "ID3":
		result, err = mp3.ReadTags(source, size)
	default:
		var header audioFileHeader
		header, err = detectAudioFile(source, size)
		if err == nil && header.kind == audioFileUnknown {
			err = ErrUnsupportedFormat
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Metadata{}, ctxErr
	}
	return Metadata{data: result}, err
}
