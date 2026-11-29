package dsp

import (
	"math"
	"slices"

	"github.com/BeatGlow/audio/dsp/fourier"
	"github.com/BeatGlow/audio/dsp/window"
)

// SQNR is the signal-to-quantization-noise ratio.
func SQNR(bits int) float64 {
	return 20 * math.Log10(math.Pow(2, float64(bits)))
}

// FrequencyPower denotes a single frequency and its magnitude in a Fast
// Fourier Transform of a signal.
type FrequencyPower struct {
	Frequency int
	Magnitude float64
}

// FrequencyPowerCalculator computes spectra from mono PCM and reuses its work
// buffers. Use one calculator per concurrent caller.
type FrequencyPowerCalculator[T sample] struct {
	SampleRate int // Samples per second.

	Window window.Window // Optional window function.

	samples []float64
	complex []complex128
}

// NewFrequencyPowerCalculator creates a mono spectrum calculator. Set
// sampleRate to the input rate in Hz. Pass nil to skip windowing.
func NewFrequencyPowerCalculator[T sample](sampleRate int, window window.Window) *FrequencyPowerCalculator[T] {
	return &FrequencyPowerCalculator[T]{
		SampleRate: sampleRate,
		Window:     window,
	}
}

// Apply returns the positive-frequency bins between DC and Nyquist, in order.
// Magnitudes are unscaled FFT magnitudes of the normalized, optionally
// windowed samples. Apply leaves samples unchanged.
//
// The input length must be a power of two of at least four. A non-nil Window
// must have at least one weight per sample. Invalid input returns dst[:0]
// without writing to dst.
//
// Apply appends len(samples)/2-1 bins to dst[:0]. It reuses dst when its
// capacity is sufficient and allocates otherwise. The returned slice contains
// exactly the bins written. Any unused destination elements are untouched.
func (c *FrequencyPowerCalculator[T]) Apply(dst []FrequencyPower, samples []T) []FrequencyPower {
	length := len(samples)
	if length < 4 || length&(length-1) != 0 || (c.Window != nil && len(c.Window) < length) {
		return dst[:0]
	}

	bins := length/2 - 1
	dst = slices.Grow(dst[:0], bins)[:bins]
	c.samples = slices.Grow(c.samples[:0], length)[:length]
	c.complex = slices.Grow(c.complex[:0], length)[:length]
	NormalizeSamples(c.samples, samples)
	if c.Window != nil {
		c.Window.Apply(c.samples)
	}
	NormalizeComplexSamples(c.complex, c.samples)
	spectrum := fourier.FFT(c.complex)

	for i := 1; i < length/2; i++ {
		freqReal := real(spectrum[i])
		freqImag := imag(spectrum[i])
		// map the magnitude for each frequency bin to the corresponding value in the map
		// using math.Sqrt(re*re + im*im) is faster than using math.Hypot(re, im)
		// see fft_test.go for details
		dst[i-1] = FrequencyPower{
			Frequency: i * c.SampleRate / length,
			Magnitude: math.Sqrt(freqReal*freqReal + freqImag*freqImag),
		}
	}

	return dst
}
