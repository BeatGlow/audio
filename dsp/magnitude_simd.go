//go:build (amd64 || arm64) && !purego

package dsp

// spectrumMagnitudes reconstructs the interior bins of two real spectra from
// the packed complex FFT. The caller provides equally sized real and imaginary
// slices and room for len(real)/2+1 bins in each destination. DC and Nyquist
// are handled by the caller because they use different scaling.
//
//go:noescape
func spectrumMagnitudes(dstL, dstR, real, imag []float32, gain float32)
