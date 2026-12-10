package filter

import "github.com/BeatGlow/audio/dsp/window"

// passTaps is the tap count of the [LowPass] and [HighPass] designs. It does
// not vary with the sample rate.
const passTaps = 62

// LowPass attenuates the frequencies in src above cutOffFrequency, using a
// Hamming-windowed sinc filter. The result is written to dst, which must be
// empty or at least as long as src. An empty dst allocates the result. LowPass
// returns nil if src is not longer than the 63 filter coefficients.
func LowPass(dst, src []float64, cutOffFrequency float64, rateHz int) []float64 {
	fir := &FIR{Sinc: &Sinc{
		Taps:            passTaps,
		RateHz:          rateHz,
		CutOffFrequency: cutOffFrequency,
		Window:          window.Hamming,
	}}
	return fir.LowPass(dst, src)
}

// HighPass attenuates the frequencies in src below cutOffFrequency, using a
// Blackman-windowed sinc filter. It treats dst and short input as [LowPass]
// does.
func HighPass(dst, src []float64, cutOffFrequency float64, rateHz int) []float64 {
	fir := &FIR{Sinc: &Sinc{
		Taps:            passTaps,
		RateHz:          rateHz,
		CutOffFrequency: cutOffFrequency,
		Window:          window.Blackman,
	}}
	return fir.HighPass(dst, src)
}
