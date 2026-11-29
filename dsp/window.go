package dsp

import "math"

// Window selects the weighting applied before a spectrum transform.
type Window uint8

const (
	Hann        Window = iota // Periodic Hann weighting.
	Rectangular               // Uniform weighting.
	Hamming                   // Periodic Hamming weighting.
)

// windowWeights orders the coefficients by FFT input position, so the window
// kernels can read and write them sequentially while loading permuted PCM.
func windowWeights(window Window, order []int, windowSize int) ([]float32, float32) {
	size := len(order)
	if window == Rectangular {
		return nil, 1 / float32(windowSize)
	}
	center, depth := 0.5, 0.5
	if window == Hamming {
		center, depth = 0.54, 0.46
	}
	weights := make([]float32, size)
	var sum float64
	for i, index := range order {
		if index >= windowSize {
			continue
		}
		weight := float32(center - depth*math.Cos(2*math.Pi*float64(index)/float64(windowSize)))
		weights[i] = weight
		sum += float64(weight)
	}
	return weights, float32(1 / sum)
}
