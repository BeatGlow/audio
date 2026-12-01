// Package decode selects and decodes audio tracks from MP4.
package decode

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	aacBitstream "github.com/BeatGlow/audio/codec/aac/bitstream"
	alacBitstream "github.com/BeatGlow/audio/codec/alac/bitstream"
	alacHeader "github.com/BeatGlow/audio/codec/alac/header"
	"github.com/BeatGlow/audio/codec/mp4"
	opusBitstream "github.com/BeatGlow/audio/codec/opus/bitstream"
	"github.com/BeatGlow/audio/codec/opus/header"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// PCMDecoder supplies PCM format and lifecycle operations for an MP4 track.
type PCMDecoder interface {
	PCMFormat() audio.Format
	Close() error
}

// OpenTrack opens the identified codec or tries enabled codecs when the
// bounded inspection lacks a track entry. The input starts at the container.
func OpenTrack(ctx context.Context, input *io.SectionReader, codecID string, registered func(string) bool) (PCMDecoder, string, error) {
	if registered != nil && codecID != "" && !registered(codecID) {
		return nil, mp4.Format + "/" + codecID, audio.ErrUnsupportedFormat
	}
	if codecID == header.Identifier {
		decoder, err := opusBitstream.OpenMP4(ctx, input)
		return decoder, mp4.Format + "/" + header.Identifier, err
	}
	if codecID != adts.Identifier && (registered == nil || registered(alacHeader.Identifier)) {
		decoder, err := alacBitstream.OpenMP4(ctx, input)
		if err == nil {
			return decoder, mp4.Format + "/" + alacHeader.Identifier, nil
		}
		if !errors.Is(err, audio.ErrUnsupportedFormat) || codecID == alacHeader.Identifier {
			return nil, mp4.Format + "/" + alacHeader.Identifier, err
		}
	}
	if registered != nil && !registered(adts.Identifier) {
		if codecID == "" && registered(header.Identifier) {
			decoder, err := opusBitstream.OpenMP4(ctx, input)
			return decoder, mp4.Format + "/" + header.Identifier, err
		}
		return nil, mp4.Format, audio.ErrUnsupportedFormat
	}
	decoder, err := aacBitstream.OpenMP4(ctx, input)
	if err != nil && codecID == "" && (registered == nil || registered(header.Identifier)) &&
		errors.Is(err, m4a.ErrUnsupported) {
		decoder, opusErr := opusBitstream.OpenMP4(ctx, input)
		if !errors.Is(opusErr, audio.ErrUnsupportedFormat) {
			return decoder, mp4.Format + "/" + header.Identifier, opusErr
		}
	}
	if err != nil {
		return nil, mp4.Format + "/" + adts.Identifier, err
	}
	return decoder, mp4.Format + "/" + adts.Identifier, nil
}

// OpenDecoder opens a seekable MP4 source using the current decoder registry.
func OpenDecoder(ctx context.Context, source io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	seeker, ok := source.(io.ReadSeeker)
	if cfg.ICYInterval != 0 || !ok {
		return audio.DecodeBackend{}, fmt.Errorf("codec: open %s: %w", mp4.Format, audio.ErrSeekRequired)
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return audio.DecodeBackend{}, fmt.Errorf("codec: open %s: %w", mp4.Format, audio.ErrSeekRequired)
	}
	end, err := seeker.Seek(0, io.SeekEnd)
	if err != nil {
		return audio.DecodeBackend{}, err
	}
	if _, err := seeker.Seek(start, io.SeekStart); err != nil {
		return audio.DecodeBackend{}, err
	}
	if start < 0 || end < start {
		return audio.DecodeBackend{}, io.ErrUnexpectedEOF
	}
	input := io.NewSectionReader(tagdata.WithReadContext(ctx, tagdata.ReaderAt(seeker)), start, end-start)
	codecID, _, trackOffset := mp4.Inspect(input, input.Size())
	native, format, err := OpenTrack(ctx, input, codecID, cfg.FormatRegistered)
	if err != nil {
		switch err {
		case io.EOF, io.ErrClosedPipe, context.Canceled, context.DeadlineExceeded:
			return audio.DecodeBackend{}, err
		default:
			return audio.DecodeBackend{}, fmt.Errorf("codec: open %s: %w", format, err)
		}
	}
	tags, _ := mp4.ReadTrackMetadata(input, input.Size(), trackOffset)
	if err := ctx.Err(); err != nil {
		return audio.DecodeBackend{}, errors.Join(err, native.Close())
	}
	return pcm.NativePCMBackend(native, format, tagdata.NewPlaybackMetadata(tags, "", nil, nil, nil, 0))
}
