//go:build !ios

package driver

import (
	"context"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/driver/coreaudio"
)

func listPlaybackOutputs(ctx context.Context) ([]PlaybackOutput, error) {
	devices, err := coreaudio.PlaybackDevices(ctx)
	if err != nil {
		return nil, err
	}
	outputs := make([]PlaybackOutput, 0, len(devices))
	for _, device := range devices {
		outputs = append(outputs, PlaybackOutput{ID: device.UID, Name: device.Name, Default: device.Default})
	}
	return outputs, nil
}

func openPlayback(ctx context.Context, id string, rateHz, channels int) (Playback, error) {
	layout := audio.Layout{audio.Mono}
	if channels == 2 {
		layout = audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		}
	}
	device, err := coreaudio.OpenPlaybackDevice(ctx, audio.Format{
		RateHz: rateHz,
		Layout: layout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, coreaudio.PlaybackOptions{}, id)
	if err != nil {
		return nil, err
	}
	return device, nil
}
