//go:build darwin && !ios

package driver

import (
	"context"
	"fmt"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/driver/coreaudio"
)

func listCaptureInputs(ctx context.Context) ([]CaptureInput, error) {
	devices, err := coreaudio.CaptureDevices(ctx)
	if err != nil {
		return nil, err
	}
	inputs := make([]CaptureInput, 0, len(devices))
	for _, device := range devices {
		inputs = append(inputs, CaptureInput{ID: device.UID, Name: device.Name, Default: device.Default})
	}
	return inputs, nil
}

// platformCapture opens id, or the default input when id is empty. The
// AudioQueue converts rate and layout, so only the sample type is chosen
// here: 16-bit signed opens as int16, other signed integers as 32-bit int32,
// and anything else as float32.
func platformCapture(ctx context.Context, id string, format audio.Format) (captureStream, error) {
	options := coreaudio.CaptureOptions{Format: format.Clone()}
	switch {
	case format.Encoding == (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}):
		return openCoreCapture[int16](ctx, id, options)
	case format.Encoding.Kind == audio.SignedPCM:
		options.Format.Encoding = audio.Encoding{Kind: audio.SignedPCM, Bits: 32}
		return openCoreCapture[int32](ctx, id, options)
	}
	options.Format.Encoding = float32Encoding
	return openCoreCapture[float32](ctx, id, options)
}

func openCoreCapture[T coreaudio.CaptureSample](
	ctx context.Context, id string, options coreaudio.CaptureOptions,
) (captureStream, error) {
	c, err := coreaudio.OpenCaptureDevice[T](ctx, id, options)
	if err != nil {
		return nil, fmt.Errorf("driver: %w", err)
	}
	return coreCapture[T]{c}, nil
}

type coreCapture[T coreaudio.CaptureSample] struct{ *coreaudio.Capture[T] }

func (c coreCapture[T]) Source() any { return c.Capture }
