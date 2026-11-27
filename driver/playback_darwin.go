//go:build !ios

package driver

import (
	"context"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver/coreaudio"
)

func openPlayback(ctx context.Context, rateHz, channels int) (Playback, error) {
	layout := audio.ChannelLayout{audio.Mono}
	if channels == 2 {
		layout = audio.ChannelLayout{audio.FrontLeft, audio.FrontRight}
	}
	device, err := coreaudio.OpenPlayback(ctx, audio.PCMFormat{
		RateHz: rateHz, Layout: layout, Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
	}, coreaudio.PlaybackOptions{})
	if err != nil {
		return nil, err
	}
	return device, nil
}
