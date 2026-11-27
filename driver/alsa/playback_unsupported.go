//go:build !linux || (!amd64 && !arm64)

package alsa

import (
	"context"

	"github.com/BeatGlow/audio"
)

func openPlaybackPCM(context.Context, PlaybackConfig, audio.PCMEncoding) (playbackPCM, audio.PCMFormat, int, error) {
	return nil, audio.PCMFormat{}, 0, ErrPlaybackUnsupported
}
