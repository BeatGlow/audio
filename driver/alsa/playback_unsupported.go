//go:build !linux || (!amd64 && !arm64)

package alsa

import (
	"context"

	"github.com/BeatGlow/audio/pcm"
)

func openPlaybackPCM(context.Context, PlaybackConfig, pcm.Encoding) (playbackPCM, pcm.Format, int, error) {
	return nil, pcm.Format{}, 0, ErrPlaybackUnsupported
}
