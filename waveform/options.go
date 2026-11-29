// Package waveform generates stereo peak envelopes for files, CUE tracks, and
// live PCM. File decoding uses the formats registered with the audio package.
package waveform

import (
	"errors"
	"fmt"
	"math"
)

const (
	Channels                   = 2     // Values per stereo peak.
	DefaultPoints              = 2048  // Peaks in a file or CUE waveform.
	DefaultFileSampleRate      = 0     // Keep the native sample rate.
	DefaultLiveSampleRate      = 48000 // Live PCM rate in Hz.
	DefaultLivePointsPerSecond = 40    // One live peak per 25 ms.

	DefaultLiveFramesPerPoint = DefaultLiveSampleRate / DefaultLivePointsPerSecond // Frames per peak.
	DefaultLiveWindowPoints   = 8 * DefaultLivePointsPerSecond                     // Eight seconds of live peaks.
)

// ErrOptions indicates an invalid waveform size or rate.
var ErrOptions = errors.New("waveform: invalid options")

// Options configures file, CUE, and live waveforms. Zero fields use the
// corresponding package defaults.
type Options struct {
	Points int // Peaks returned for a file or CUE track.

	// SampleRate requests decoder output in Hz for files and CUE tracks.
	// For live waveforms it describes the supplied PCM, which must already
	// be at that rate.
	SampleRate int

	LivePointsPerSecond int // Peaks emitted per second of live PCM.
	LiveWindowPoints    int // Completed live peaks to retain.
}

func (o Options) fileOptions() (Options, error) {
	if o.Points < 0 || o.Points > math.MaxInt/16 || o.SampleRate < 0 {
		return Options{}, fmt.Errorf("%w: %d points at %d Hz", ErrOptions, o.Points, o.SampleRate)
	}
	if o.Points == 0 {
		o.Points = DefaultPoints
	}
	return o, nil
}
