package codec

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/flac"
	wave "github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/m4a/box"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// ReadMetadata reads tags and artwork descriptors without decoding PCM or
// changing the file position. The source remains caller-owned. Keep it open
// for any artwork readers obtained from the result. Malformed metadata can
// return the fields already collected alongside an error. A nil context
// returns [audio.ErrNilContext].
func ReadMetadata(ctx context.Context, src io.ReaderAt, size int64) (audio.Metadata, error) {
	if ctx == nil {
		return audio.Metadata{}, audio.ErrNilContext
	}
	result, format, err := readMetadata(ctx, src, size, 0)
	return metadataSnapshot(result), codecError("read metadata", format, err)
}

func readMetadata(ctx context.Context, src io.ReaderAt, size int64, selectedTrack uint64) (tagdata.Result, string, error) {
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
	case string(prefix[:]) == flac.Signature:
		format = CodecFLAC
		result, err = flac.ReadTags(source, size)
	case string(prefix[:len(mp3.ID3Signature)]) == mp3.ID3Signature:
		format = "ID3"
		result, err = mp3.ReadTags(source, size)
	default:
		var header audioFileHeader
		header, err = detectAudioFile(source, size)
		if err == nil {
			format = header.formatName()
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
				err = audio.ErrUnsupportedFormat
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return tagdata.Result{}, format, ctxErr
	}
	return result, format, err
}

func metadataSnapshot(result tagdata.Result) audio.Metadata {
	var fields []audio.SourceTag
	for _, field := range result.Texts {
		fields = append(fields, audio.SourceTag{
			Namespace:  field.Namespace,
			Name:       field.Name,
			Qualifier:  field.Qualifier,
			Values:     field.Values,
			Language:   field.Language,
			Locale:     field.Locale,
			Scope:      audio.TagScope(field.Scope),
			Key:        field.Key,
			Normalized: field.Normalized,
		})
	}
	var artwork []audio.Artwork
	for _, image := range result.Pictures {
		artwork = append(
			artwork,
			audio.NewArtwork(
				image.MIMEType,
				audio.ArtworkRole(image.Role),
				image.Description,
				image.Size,
				image.Open,
			),
		)
	}
	return audio.NewMetadata(fields, artwork)
}
