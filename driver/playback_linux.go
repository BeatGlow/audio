//go:build !android && (amd64 || arm64)

package driver

import (
	"context"

	"github.com/BeatGlow/audio/driver/alsa"
)

func listPlaybackOutputs(ctx context.Context) ([]PlaybackOutput, error) {
	devices, err := alsa.PlaybackDevices(ctx)
	if err != nil {
		return nil, err
	}
	outputs := make([]PlaybackOutput, 0, len(devices))
	for _, device := range devices {
		outputs = append(outputs, PlaybackOutput{
			ID:      device.Name,
			Name:    device.Description,
			Default: device.Name == "default",
		})
	}
	return outputs, nil
}

func openPlayback(ctx context.Context, id string, rateHz, channels int) (Playback, error) {
	device, err := alsa.OpenPlayback[float32](ctx, alsa.PlaybackConfig{
		Device:   id,
		RateHz:   rateHz,
		Channels: channels,
	})
	if err != nil {
		return nil, err
	}
	return device, nil
}
