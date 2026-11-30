// Package driver lists and opens playback outputs on the host platform.
package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
)

// ErrPlaybackUnsupported reports that the host has no supported playback backend.
var ErrPlaybackUnsupported = errors.New("driver: playback is unsupported on this platform")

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

// PlaybackOutput describes an output that can be selected for playback.
type PlaybackOutput struct {
	ID      string // Pass to [OpenPlaybackOutput].
	Name    string
	Default bool
}

// ListPlaybackOutputs reports the outputs exposed by the platform. On Linux,
// the list includes ALSA PCM names and configured plugins.
func ListPlaybackOutputs(ctx context.Context) ([]PlaybackOutput, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	outputs, err := listPlaybackOutputs(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(outputs, func(a, b PlaybackOutput) int {
		if a.Default != b.Default {
			if a.Default {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return outputs, nil
}

// OpenPlayback opens the platform's default output using CoreAudio on macOS
// or ALSA on Linux AMD64 and ARM64. Request one channel for mono or two for
// stereo. Use the returned PCMFormat to build sources at the negotiated
// sample rate and channel order. The context governs the lifetime of playback.
// A nil context returns [audio.ErrNilContext].
func OpenPlayback(ctx context.Context, rateHz, channels int) (Playback, error) {
	return OpenPlaybackOutput(ctx, "", rateHz, channels)
}

// OpenPlaybackOutput opens the given [PlaybackOutput.ID]. An empty or "default"
// ID selects the system default. On Linux, a configured ALSA PCM name can also
// be used directly. Pass the negotiated PCM format to the playback source.
func OpenPlaybackOutput(ctx context.Context, id string, rateHz, channels int) (Playback, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if rateHz <= 0 || channels < 1 || channels > 2 {
		return nil, fmt.Errorf("%w: playback requires a positive rate and one or two channels", audio.ErrFormat)
	}
	if id == "default" {
		id = ""
	}
	return openPlayback(ctx, id, rateHz, channels)
}
