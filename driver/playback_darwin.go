//go:build !ios

package driver

import (
	"context"

	"github.com/BeatGlow/audio/driver/coreaudio"
	"github.com/BeatGlow/audio/pcm"
)

func openPlayback(ctx context.Context, rateHz, channels int) (Playback, error) {
	layout := pcm.ChannelLayout{pcm.Mono}
	if channels == 2 {
		layout = pcm.ChannelLayout{pcm.FrontLeft, pcm.FrontRight}
	}
	device, err := coreaudio.OpenPlayback(ctx, pcm.Format{
		RateHz: rateHz, Layout: layout, Encoding: pcm.Encoding{Kind: pcm.FloatPCM, Bits: 32},
	}, coreaudio.PlaybackOptions{})
	if err != nil {
		return nil, err
	}
	return device, nil
}
