//go:build (amd64 || arm64) && !purego

package dsp

// The slices describe the same number of frames. The size must be a
// multiple of four, and order maps FFT input positions to PCM positions.
//
//go:noescape
func hann(real, imag []float32, src []Stereo, weights []float32, order []int)

//go:noescape
func hamming(real, imag []float32, src []Stereo, weights []float32, order []int)
