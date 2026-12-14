//go:build !android && (amd64 || arm64)

package driver

import (
	"context"
	"fmt"

	"github.com/BeatGlow/audio"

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

func platformBackend(ctx context.Context, id string) (backend, error) {
	layout, err := alsa.DeviceLayout(ctx, id)
	if err != nil {
		return nil, err
	}
	return alsaBackend{id: id, device: layout}, nil
}

type alsaBackend struct {
	id     string
	device audio.Layout
}

func (b alsaBackend) layout() audio.Layout { return b.device }

func (b alsaBackend) open(ctx context.Context, format audio.Format, timing playbackOptions) (stream, error) {
	config := alsa.PlaybackConfig{
		Device: b.id, RateHz: format.RateHz, Channels: len(format.Layout),
		PeriodTime: timing.period, BufferTime: timing.buffer,
	}
	switch format.Encoding {
	case audio.Encoding{Kind: audio.SignedPCM, Bits: 16}:
		return openALSA[int16](ctx, config)
	case audio.Encoding{Kind: audio.SignedPCM, Bits: 24}:
		config.Bits = 24
		return openALSA[int32](ctx, config)
	case audio.Encoding{Kind: audio.SignedPCM, Bits: 32}:
		config.Bits = 32
		return openALSA[int32](ctx, config)
	case float32Encoding:
		return openALSA[float32](ctx, config)
	}
	return nil, fmt.Errorf("%w: ALSA playback does not open %+v", audio.ErrFormat, format.Encoding)
}

func openALSA[T alsa.PlaybackSample](ctx context.Context, config alsa.PlaybackConfig) (stream, error) {
	p, err := alsa.OpenPlayback[T](ctx, config)
	if err != nil {
		return nil, err
	}
	return alsaStream[T]{p}, nil
}

// alsaStream reports positions when the PCM has a channel map.
type alsaStream[T alsa.PlaybackSample] struct{ *alsa.Playback[T] }

func (s alsaStream[T]) Sink() any { return s.Playback }

func (s alsaStream[T]) NamesChannels() bool { return s.HasChannelMap() }
