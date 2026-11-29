// Package driver opens the default audio playback device for the host platform.
package driver

import (
	"context"
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
)

// ErrPlaybackUnsupported reports that the host has no supported playback backend.
var ErrPlaybackUnsupported = errors.New("driver: default playback is unsupported on this platform")

// Playback is a device-backed float32 PCM sink. Call Drain to play queued
// frames and Close to release the device.
type Playback interface {
	audio.Sink[float32]
	audio.BlockSizeHint
	// Drain waits for the device to play frames it already accepted.
	Drain() error
	// Close releases the device. Call Drain first to let queued audio finish.
	Close() error
}

// OpenPlayback opens the platform's default output using CoreAudio on macOS
// or ALSA on Linux AMD64 and ARM64. Request one channel for mono or two for
// stereo. Use the returned PCMFormat to build sources at the negotiated
// sample rate and channel order. The context governs the lifetime of playback.
// A nil context returns [audio.ErrNilContext].
func OpenPlayback(ctx context.Context, rateHz, channels int) (Playback, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if rateHz <= 0 || channels < 1 || channels > 2 {
		return nil, fmt.Errorf("%w: playback requires a positive rate and one or two channels", audio.ErrFormat)
	}
	return openPlayback(ctx, rateHz, channels)
}
