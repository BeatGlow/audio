//go:build !ios

package driver

import (
	"context"
	"fmt"
	"slices"
	"time"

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

func platformBackend(ctx context.Context, id string) (backend, error) {
	layout, err := coreaudio.PlaybackLayout(ctx, id)
	if err != nil {
		return nil, err
	}
	return coreBackend{id: id, device: layout}, nil
}

type coreBackend struct {
	id     string
	device audio.Layout
}

func (b coreBackend) layout() audio.Layout { return b.device }

func (b coreBackend) open(ctx context.Context, format audio.Format, timing playbackOptions) (stream, error) {
	options := coreOptions(format.RateHz, timing)
	switch format.Encoding {
	case audio.Encoding{Kind: audio.SignedPCM, Bits: 16}:
		return openCoreAudio[int16](ctx, b, format, options)
	case audio.Encoding{Kind: audio.SignedPCM, Bits: 24}, audio.Encoding{Kind: audio.SignedPCM, Bits: 32}:
		return openCoreAudio[int32](ctx, b, format, options)
	case float32Encoding:
		return openCoreAudio[float32](ctx, b, format, options)
	}
	return nil, fmt.Errorf("%w: CoreAudio playback does not open %+v", audio.ErrFormat, format.Encoding)
}

// coreOptions turns the requested timing into queue buffers: one period per
// buffer, and as many buffers as fill the requested buffer time. Core Audio
// queues take the source rate, so sizes in frames hold at that rate. A zero
// time keeps the coreaudio default.
func coreOptions(rate int, timing playbackOptions) coreaudio.PlaybackOptions {
	var o coreaudio.PlaybackOptions
	frames := func(d time.Duration) int {
		return int((int64(rate)*int64(d) + int64(time.Second)/2) / int64(time.Second))
	}
	if timing.period > 0 {
		o.BlockFrames = min(max(1, frames(timing.period)), coreaudio.MaxBlockFrames)
	}
	if timing.buffer > 0 {
		block := o.BlockFrames
		if block == 0 {
			block = coreaudio.DefaultBlockFrames
		}
		o.QueueBuffers = min(max(2, (frames(timing.buffer)+block-1)/block), coreaudio.MaxQueueBuffers)
	}
	return o
}

func openCoreAudio[T coreaudio.PlaybackSample](ctx context.Context, b coreBackend, format audio.Format, options coreaudio.PlaybackOptions) (stream, error) {
	p, err := coreaudio.OpenPlaybackDevice[T](ctx, format, options, b.id)
	if err != nil {
		return nil, err
	}
	return coreStream[T]{Playback: p, device: b.device}, nil
}

type coreStream[T coreaudio.PlaybackSample] struct {
	*coreaudio.Playback[T]
	device audio.Layout
}

func (s coreStream[T]) Sink() any { return s.Playback }

func (s coreStream[T]) NamesChannels() bool {
	return deviceHasAllChannels(s.device, s.PCMFormat().Layout)
}

// deviceHasAllChannels reports whether the device layout has every channel of
// layout. CoreAudio mixes a missing channel into the device's own with an
// unnormalized downmix that can clip, so the audio package converts instead.
func deviceHasAllChannels(device, layout audio.Layout) bool {
	return !slices.ContainsFunc(layout, func(c audio.Channel) bool { return !slices.Contains(device, c) })
}
