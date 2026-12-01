package codec

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	apestream "github.com/BeatGlow/audio/codec/ape/bitstream"
	dsdstream "github.com/BeatGlow/audio/codec/dsd/bitstream"
	flacheader "github.com/BeatGlow/audio/codec/flac/header"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
	"github.com/BeatGlow/audio/codec/mp4"
	"github.com/BeatGlow/audio/codec/ogg"
	ogginspect "github.com/BeatGlow/audio/codec/ogg/inspect"
	"github.com/BeatGlow/audio/codec/wma/asf"
	"github.com/BeatGlow/audio/internal/aiff"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

// ReadMetadata reads tags and artwork descriptors without decoding PCM or
// changing the file position. The source remains caller-owned. Keep it open
// for any artwork readers obtained from the result. Malformed metadata can
// return the fields already collected alongside an error. A nil context
// returns [audio.ErrNilContext].
func ReadMetadata(ctx context.Context, src io.ReaderAt, size int64) (tag.Metadata, error) {
	if ctx == nil {
		return tag.Metadata{}, audio.ErrNilContext
	}
	result, format, err := readMetadata(ctx, src, size)
	return result.Metadata(), metadataError(format, err)
}

func readMetadata(ctx context.Context, src io.ReaderAt, size int64) (tagdata.Result, string, error) {
	if err := ctx.Err(); err != nil {
		return tagdata.Result{}, "", err
	}
	if src == nil || size < 0 {
		return tagdata.Result{}, "", audio.ErrUnsupportedFormat
	}
	source := tagdata.WithReadContext(ctx, io.NewSectionReader(src, 0, size))
	var prefix [4]byte
	if _, err := source.ReadAt(prefix[:], 0); err != nil {
		return tagdata.Result{}, "", err
	}
	var result tagdata.Result
	var err error
	var format string
	switch {
	case string(prefix[:]) == flacheader.Signature:
		format = flacheader.Identifier
		result, err = flacheader.ReadTags(source, size)
	case string(prefix[:len(mp3.ID3Signature)]) == mp3.ID3Signature:
		format = "ID3"
		result, err = mp3.ReadTags(source, size)
		if _, ok := apestream.PayloadAfterID3(source, size); ok {
			format = apestream.Identifier
			trailing, tagErr := apestream.ReadTags(source, size)
			trailing.Texts = append(trailing.Texts, result.Texts...)
			trailing.Pictures = append(trailing.Pictures, result.Pictures...)
			result, err = trailing, errors.Join(err, tagErr)
		}
	default:
		var header audioFileHeader
		header, err = detectAudioFile(source, size)
		if err == nil {
			format = header.formatName()
			switch header.kind {
			case audioFileAPE:
				result, err = apestream.ReadTags(source, size)
			case audioFileWAV:
				result, err = wave.ReadTags(source, size)
			case audioFileDSF, audioFileDFF:
				result, err = dsdstream.ReadTags(source, size, format)
			case audioFileAIFF, audioFileAIFC:
				result, err = aiff.ReadTags(source, size)
			case audioFileMP4:
				result, err = mp4.ReadTrackMetadata(source, size, header.trackOffset)
			case audioFileOgg:
				result, format, err = ogginspect.ReadMetadata(io.NewSectionReader(source, 0, size))
				if errors.Is(err, ogg.ErrNoMatchingStream) {
					err = audio.ErrUnsupportedFormat
				}
			case audioFileASF:
				result, err = asf.ReadTags(source, size)
			case audioFileMatroska:
				result, err = matroskastream.ReadTags(ctx, source, size, 0)
			case audioFileUnknown:
				err = audio.ErrUnsupportedFormat
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return tagdata.Result{}, format, ctxErr
	}
	return result, format, err
}

func metadataError(format string, err error) error {
	switch err {
	case nil, io.EOF, io.ErrClosedPipe, context.Canceled, context.DeadlineExceeded:
		return err
	}
	if format == "" {
		if err == io.ErrUnexpectedEOF {
			return err
		}
		return fmt.Errorf("codec: read metadata: %w", err)
	}
	return fmt.Errorf("codec: read metadata %s: %w", format, err)
}
