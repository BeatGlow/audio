// Package waveform generates stereo peak envelopes for files, CUE tracks, and
// live PCM. File decoding uses the formats registered with the audio package.
package waveform

import (
	"errors"
	"fmt"
	"math"
)

const (
	// Channels is the number of values in a stereo peak.
	Channels = 2
	// DefaultPoints is the number of peaks in a file or CUE track waveform.
	DefaultPoints = 2048
	// DefaultFileSampleRate keeps the decoder's native rate.
	DefaultFileSampleRate = 0
	// DefaultLiveSampleRate is the expected live PCM rate in Hz.
	DefaultLiveSampleRate = 48000
	// DefaultLivePointsPerSecond produces a live peak every 25 milliseconds.
	DefaultLivePointsPerSecond = 40
	// DefaultLiveFramesPerPoint is the bin size at the default live rates.
	DefaultLiveFramesPerPoint = DefaultLiveSampleRate / DefaultLivePointsPerSecond
	// DefaultLiveWindowPoints retains eight seconds at the default point rate.
	DefaultLiveWindowPoints = 8 * DefaultLivePointsPerSecond
)

// ErrOptions indicates an invalid waveform size or rate.
var ErrOptions = errors.New("waveform: invalid options")

// Options configures file, CUE, and live waveforms. Zero fields use the
// corresponding package defaults.
type Options struct {
	// Points is the number of peaks returned for a file or CUE track.
	Points int

	// SampleRate requests decoder output in Hz for files and CUE tracks.
	// For live waveforms it describes the supplied PCM, which must already
	// be at that rate.
	SampleRate int

	// LivePointsPerSecond controls how often the live waveform emits a peak.
	LivePointsPerSecond int
	// LiveWindowPoints is the number of completed peaks retained for live PCM.
	LiveWindowPoints int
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
