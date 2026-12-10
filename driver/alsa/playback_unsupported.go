//go:build !linux || (!amd64 && !arm64)

package alsa

import (
	"context"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
)

func openPlaybackPCM(context.Context, PlaybackConfig, audio.Encoding) (playbackPCM, audio.Format, int, bool, error) {
	return nil, audio.Format{}, 0, false, driver.ErrUnsupported
}

func deviceLayout(context.Context, string) (audio.Layout, error) {
	return nil, driver.ErrUnsupported
}
