package codec

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/audiocodec"
)

// ReadMetadata reads file tags and artwork without decoding PCM.
func ReadMetadata(ctx context.Context, src io.ReaderAt, size int64) (audio.Metadata, error) {
	return audiocodec.ReadMetadata(ctx, src, size)
}
