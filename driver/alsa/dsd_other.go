//go:build !linux || (!amd64 && !arm64)

package alsa

import (
	"context"

	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/media"
)

func playDSD(context.Context, string, media.DSDSource, media.DSDFormat, DSDMode) error {
	return driver.ErrUnsupported
}
