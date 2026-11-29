//go:build !linux || (!amd64 && !arm64)

package alsa

import (
	"context"

	"github.com/BeatGlow/audio"
)

func playDSD(context.Context, string, audio.DSDSource, audio.DSDFormat, DSDMode) error {
	return ErrPlaybackUnsupported
}
