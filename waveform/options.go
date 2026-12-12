// Package waveform generates stereo peak envelopes.
//
// It covers files, CUE tracks and live PCM. File decoding uses the formats
// registered with [github.com/BeatGlow/audio/media].
package waveform

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/BeatGlow/audio"
)

const (
	Channels                   = 2     // Values per stereo peak.
	DefaultPoints              = 2048  // Peaks in a file or CUE waveform.
	DefaultFileRateHz          = 0     // Keep the native sample rate.
	DefaultLiveRateHz          = 48000 // Live PCM rate in Hz.
	DefaultLivePointsPerSecond = 40    // One live peak per 25 ms.

	DefaultLiveFramesPerPoint = DefaultLiveRateHz / DefaultLivePointsPerSecond // Frames per peak.
	DefaultLiveWindowPoints   = 8 * DefaultLivePointsPerSecond                 // Eight seconds of live peaks.
)

// ErrDurationLimit indicates that a file decodes to more audio than
// [Options.MaxDuration] allows.
var ErrDurationLimit = errors.New("waveform: duration limit exceeded")

// ErrOptions indicates an invalid waveform size or rate. It matches
// [audio.ErrFormat].
var ErrOptions error = optionsError{}

type optionsError struct{}

func (optionsError) Error() string        { return "waveform: invalid options" }
func (optionsError) Is(target error) bool { return target == audio.ErrFormat }

// Options configures [File], [CUETrack] and [CUETracks]. Zero fields use the
// corresponding package defaults.
type Options struct {
	Points int // Peaks returned for a file or CUE track.

	// RateHz requests decoder output in Hz. Zero keeps the native rate.
	RateHz int

	// PacketLimit bounds the cumulative packets read from a file. Zero leaves
	// it unset. A negative limit is invalid. CUE tracks ignore it.
	PacketLimit int

	// MaxDuration bounds the decoded audio of a file. Zero leaves it unset. A
	// negative duration is invalid. CUE tracks ignore it.
	MaxDuration time.Duration
}

// StreamOptions configures [NewStream]. Zero fields use the corresponding
// package defaults.
type StreamOptions struct {
	// RateHz describes the supplied PCM, which must already be at that rate.
	RateHz int

	PointsPerSecond int // Peaks emitted per second of live PCM.
	WindowPoints    int // Completed live peaks to retain.
}

func (o Options) fileOptions() (Options, error) {
	if o.Points < 0 || o.Points > math.MaxInt/16 || o.RateHz < 0 || o.PacketLimit < 0 || o.MaxDuration < 0 {
		return Options{}, fmt.Errorf("%w: %d points at %d Hz with packet limit %d and max duration %v", ErrOptions, o.Points, o.RateHz, o.PacketLimit, o.MaxDuration)
	}
	if o.Points == 0 {
		o.Points = DefaultPoints
	}
	return o, nil
}
