// Package filter designs and applies FIR filters.
//
// [LowPass] and [HighPass] filter a sample slice with preset designs. For other
// designs, [Sinc] calculates windowed low-pass and high-pass coefficients and
// [FIR] applies them. [Delay] puts silence in front of an
// [github.com/BeatGlow/audio.Source].
package filter

import (
	"math"

	"github.com/BeatGlow/audio/dsp/window"
)

// Sinc designs a windowed-sinc filter. The sinc function, short for "sine
// cardinal", is also called the sampling function. See
// http://mathworld.wolfram.com/SincFunction.html.
type Sinc struct {
	CutOffFrequency float64

	RateHz int

	// Taps is the number of samples the filter looks back, and the filter has
	// Taps+1 coefficients. More taps give a sharper transition at the cost of
	// more delay.
	Taps int

	Window window.GeneratorFunc // Window function to apply.

	lpCoefficients []float64
	hpCoefficients []float64
}

// LowPassCoefficients returns the coefficients of a low-pass filter. The result
// is cached.
func (s *Sinc) LowPassCoefficients() []float64 {
	if s == nil {
		return nil
	}
	if len(s.lpCoefficients) > 0 {
		return s.lpCoefficients
	}
	size := s.Taps + 1
	// sample rate is 2 pi radians per second.
	// we get the cutoff frequency in radians per second
	b := (2 * math.Pi) * s.TransitionFrequency()
	s.lpCoefficients = make([]float64, size)
	// we use a window of size taps + 1
	winData := s.Window(size)

	// we only do half the taps because the coefs are symmetric
	// but we fill up all the coefs
	for i := 0; i < (s.Taps / 2); i++ {
		c := float64(i) - float64(s.Taps)/2
		y := math.Sin(c*b) / (math.Pi * c)
		s.lpCoefficients[i] = y * winData[i]
		s.lpCoefficients[size-1-i] = s.lpCoefficients[i]
	}

	// then we do the ones we missed in case we have an odd number of taps
	s.lpCoefficients[s.Taps/2] = 2 * s.TransitionFrequency() * winData[s.Taps/2]
	return s.lpCoefficients
}

// HighPassCoefficients returns the coefficients of a high-pass filter. The
// result is cached.
func (s *Sinc) HighPassCoefficients() []float64 {
	if s == nil {
		return nil
	}
	if len(s.hpCoefficients) > 0 {
		return s.hpCoefficients
	}

	// we take the low-pass coefficients and invert them
	size := s.Taps + 1
	s.hpCoefficients = make([]float64, size)
	lowPassCoefs := s.LowPassCoefficients()
	winData := s.Window(size)

	for i := 0; i < (s.Taps / 2); i++ {
		s.hpCoefficients[i] = -lowPassCoefs[i]
		s.hpCoefficients[size-1-i] = s.hpCoefficients[i]
	}
	s.hpCoefficients[s.Taps/2] = (1 - 2*s.TransitionFrequency()) * winData[s.Taps/2]
	return s.hpCoefficients
}

// TransitionFrequency returns the ratio of the cutoff frequency to the sample
// rate.
func (s *Sinc) TransitionFrequency() float64 {
	if s == nil {
		return 0
	}
	return s.CutOffFrequency / float64(s.RateHz)
}
