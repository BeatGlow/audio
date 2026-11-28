package audiocodec

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/codec/flac"
	"github.com/BeatGlow/audio/codec/mp3"
	"github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/internal/aiff"
	flacformat "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/m4a/box"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// ReadMetadata reads tags and artwork descriptors without decoding PCM or
// changing the file position. The source remains caller-owned. Keep it open
// for any artwork readers obtained from the result. Malformed metadata can
// return the fields already collected alongside an error.
func ReadMetadata(ctx context.Context, src io.ReaderAt, size int64) (Metadata, error) {
	return readMetadata(ctx, src, size, 0)
}

func readMetadata(ctx context.Context, src io.ReaderAt, size int64, selectedTrack uint64) (Metadata, error) {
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
	case string(prefix[:]) == flacformat.Signature:
		result, err = flac.ReadTags(source, size)
	case string(prefix[:len(mp3.ID3Signature)]) == mp3.ID3Signature:
		result, err = mp3.ReadTags(source, size)
	default:
		var header audioFileHeader
		header, err = detectAudioFile(source, size)
		if err == nil {
			switch header.kind {
			case audioFileWAV:
				result, err = wave.ReadTags(source, size)
			case audioFileAIFF, audioFileAIFC:
				result, err = aiff.ReadTags(source, size)
			case audioFileMP4:
				result, err = box.ReadTags(source, size, header.trackOffset)
			case audioFileMatroska:
				result, err = readMatroskaTags(ctx, source, size, selectedTrack)
			case audioFileUnknown:
				err = ErrUnsupportedFormat
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Metadata{}, ctxErr
	}
	return Metadata{data: result}, err
}
