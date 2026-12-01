package bitstream

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd/header"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// OpenDecoder prepares registered DSD playback for the specified container.
func OpenDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig, container string) (audio.DecodeBackend, error) {
	if cfg.ICYInterval == 0 {
		if seeker, ok := input.(io.ReadSeeker); ok {
			if start, err := seeker.Seek(0, io.SeekCurrent); err == nil {
				var readTags func(io.ReaderAt, int64) (tagdata.Result, error)
				if container != header.WavPackFormat {
					readTags = func(file io.ReaderAt, size int64) (tagdata.Result, error) {
						return header.ReadTags(file, size, container)
					}
				}
				return pcm.OpenPCMFile(ctx, seeker, start, container, func(ctx context.Context, file *io.SectionReader) (PCMDecoder, error) {
					return OpenFile(ctx, file, container, cfg.SampleRate)
				}, readTags)
			}
		}
	}
	return pcm.OpenPCM(ctx, input, cfg, container, func(ctx context.Context, r io.Reader) (PCMDecoder, error) {
		return OpenStream(ctx, r, container, cfg.SampleRate)
	}, nil, nil)
}
