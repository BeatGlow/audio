package filter

// FIR represents a Finite Impulse Response filter taking a sinc.
// https://en.wikipedia.org/wiki/Finite_impulse_response
type FIR struct {
	Sinc *Sinc
}

// LowPass applies a low-pass filter to src with the coefficients of f.Sinc, as
// [FIR.Convolve] does.
func (f *FIR) LowPass(dst, src []float64) []float64 {
	return f.Convolve(dst, src, f.Sinc.LowPassCoefficients())
}

// HighPass applies a high-pass filter to src with the coefficients of f.Sinc,
// as [FIR.Convolve] does.
func (f *FIR) HighPass(dst, src []float64) []float64 {
	return f.Convolve(dst, src, f.Sinc.HighPassCoefficients())
}

// Convolve convolves src with kernels and writes the result to dst. The kernels
// are the filter weights and must be shorter than src. An empty dst allocates
// the result, and any other dst must be at least as long as src. Convolve
// returns nil when f is nil or src is not longer than kernels.
func (f *FIR) Convolve(dst, src, kernels []float64) []float64 {
	if f == nil {
		return nil
	}
	if len(src) <= len(kernels) {
		// Provided data set is not greater than the filter weights.
		return nil
	}

	if len(dst) == 0 {
		dst = make([]float64, len(src))
	}
	for i := range kernels {
		var sum float64

		for j := range i {
			sum += (src[j] * kernels[len(kernels)-(1+i-j)])
		}
		dst[i] = sum
	}

	for i := len(kernels); i < len(src); i++ {
		var sum float64
		for j := range kernels {
			sum += (src[i-j] * kernels[j])
		}
		dst[i] = sum
	}

	return dst
}
