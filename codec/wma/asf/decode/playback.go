package decode

import (
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio/codec/wma/asf"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// OpenDecoder opens a seekable ASF source for WMA playback.
func OpenDecoder(ctx context.Context, source io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	seeker, ok := source.(io.ReadSeeker)
	if cfg.ICYInterval != 0 || !ok {
		return audio.DecodeBackend{}, pcm.PCMError("open", asf.FormatName, audio.ErrSeekRequired)
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil {
		return audio.DecodeBackend{}, pcm.PCMError("open", asf.FormatName, audio.ErrSeekRequired)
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
	d, err := Open(ctx, input)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return audio.DecodeBackend{}, ctxErr
		}
		return audio.DecodeBackend{}, pcm.PCMError("open", asf.FormatName, err)
	}
	if err := ctx.Err(); err != nil {
		return audio.DecodeBackend{}, errors.Join(err, d.Close())
	}
	metadata := tagdata.NewPlaybackMetadata(d.MetadataTags(), "", nil, nil, nil, 0)
	return pcm.NativePCMBackend(d, asf.FormatName, metadata)
}
