// Package bitstream decodes and muxes Matroska and WebM audio.
package bitstream

import (
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/matroska/ebml"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// OpenDecoder opens a seekable Matroska or WebM source for audio playback.
func OpenDecoder(ctx context.Context, source io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	seeker, ok := source.(io.ReadSeeker)
	if cfg.ICYInterval != 0 || !ok {
		return audio.DecodeBackend{}, pcm.PCMError("open", ebml.Format, audio.ErrSeekRequired)
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return audio.DecodeBackend{}, pcm.PCMError("open", ebml.Format, audio.ErrSeekRequired)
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
	reader := tagdata.ReaderAt(seeker)
	input := io.NewSectionReader(tagdata.WithReadContext(ctx, reader), start, end-start)
	d, name, err := OpenTrack(ctx, input, reader, cfg.MatroskaPacketLimit())
	if ctxErr := ctx.Err(); ctxErr != nil {
		if d != nil {
			ctxErr = errors.Join(ctxErr, d.Close())
		}
		return audio.DecodeBackend{}, ctxErr
	}
	if err != nil {
		return audio.DecodeBackend{}, pcm.PCMError("open", name, err)
	}
	// Keep fields gathered before an error in optional tags.
	tags, _ := ebml.ReadTags(ctx, input, input.Size(), d.TrackNumber())
	if err := ctx.Err(); err != nil {
		return audio.DecodeBackend{}, errors.Join(err, d.Close())
	}
	return pcm.PCMBackend[any](d, name, tagdata.NewPlaybackMetadata(tags, "", nil, nil, nil, 0)), nil
}
