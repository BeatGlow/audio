//go:build !android && (amd64 || arm64)

package driver

import (
	"context"
	"errors"
	"fmt"
	"syscall"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/driver/alsa"
)

func listCaptureInputs(ctx context.Context) ([]CaptureInput, error) {
	devices, err := alsa.CaptureDevices(ctx)
	if err != nil {
		return nil, err
	}
	inputs := make([]CaptureInput, 0, len(devices))
	for _, device := range devices {
		inputs = append(inputs, CaptureInput{
			ID:      device.Name,
			Name:    device.Description,
			Default: device.Name == "default",
		})
	}
	return inputs, nil
}

// captureEncodings lists the encodings to try, the requested one first. A
// hardware PCM often lacks float32, so the integer widths follow.
func captureEncodings(requested audio.Encoding) []audio.Encoding {
	first := backendEncoding(requested)
	list := []audio.Encoding{first}
	for _, e := range []audio.Encoding{
		{Kind: audio.SignedPCM, Bits: 16},
		{Kind: audio.SignedPCM, Bits: 32},
		float32Encoding,
	} {
		if e != first {
			list = append(list, e)
		}
	}
	return list
}

func platformCapture(ctx context.Context, id string, format audio.Format) (captureStream, error) {
	config := alsa.CaptureConfig{Device: id, RateHz: format.RateHz, Channels: len(format.Layout)}
	var first error
	for _, encoding := range captureEncodings(format.Encoding) {
		config.Bits = 0
		var s captureStream
		var err error
		switch encoding {
		case audio.Encoding{Kind: audio.SignedPCM, Bits: 16}:
			s, err = openALSACapture[int16](ctx, config)
		case audio.Encoding{Kind: audio.SignedPCM, Bits: 24}:
			config.Bits = 24
			s, err = openALSACapture[int32](ctx, config)
		case audio.Encoding{Kind: audio.SignedPCM, Bits: 32}:
			s, err = openALSACapture[int32](ctx, config)
		case float32Encoding:
			s, err = openALSACapture[float32](ctx, config)
		default:
			err = fmt.Errorf("%w: ALSA capture does not open %+v", audio.ErrFormat, encoding)
		}
		if err == nil {
			return s, nil
		}
		first = errors.Join(first, err)
		// Another encoding helps only when the device refused this one.
		if !errors.Is(err, syscall.EINVAL) {
			return nil, err
		}
	}
	return nil, first
}

func openALSACapture[T alsa.CaptureSample](ctx context.Context, config alsa.CaptureConfig) (captureStream, error) {
	c, err := alsa.OpenCapture[T](ctx, config)
	if err != nil {
		return nil, err
	}
	return alsaCaptureStream[T]{c}, nil
}

type alsaCaptureStream[T alsa.CaptureSample] struct{ *alsa.Capture[T] }

func (s alsaCaptureStream[T]) Source() any { return s.Capture }
