//go:build !linux || (!amd64 && !arm64)

package alsa

import (
	"context"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
)

func openCapturePCM(context.Context, CaptureConfig, audio.Encoding) (capturePCM, audio.Format, error) {
	return nil, audio.Format{}, driver.ErrUnsupported
}
