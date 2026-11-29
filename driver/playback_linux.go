//go:build !android && (amd64 || arm64)

package driver

import (
	"context"

	"github.com/BeatGlow/audio/driver/alsa"
)

func openPlayback(ctx context.Context, rateHz, channels int) (Playback, error) {
	device, err := alsa.OpenPlayback[float32](ctx, alsa.PlaybackConfig{
		RateHz:   rateHz,
		Channels: channels,
	})
	if err != nil {
		return nil, err
	}
	return device, nil
}
