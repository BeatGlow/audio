//go:build !linux || (!amd64 && !arm64)

package alsa

import (
	"context"

	"github.com/BeatGlow/audio"
)

func openPlaybackPCM(context.Context, PlaybackConfig, audio.Encoding) (playbackPCM, audio.Format, int, error) {
	return nil, audio.Format{}, 0, ErrPlaybackUnsupported
}
