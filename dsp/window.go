package dsp

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio/dsp/window"
)

// windowWeights orders the coefficients by transform input position, so the
// window kernels can read and write them sequentially while loading permuted
// PCM. It returns the weights and the reciprocal of their sum. Uniform windows
// return nil weights, which selects a plain copy of the input.
func windowWeights(generate window.GeneratorFunc, order []int, windowSize int) ([]float32, float32, error) {
	uniformGain := 1 / float32(windowSize)
	if generate == nil {
		return nil, uniformGain, nil
	}
	coefficients := generate(windowSize)
	if len(coefficients) != windowSize {
		return nil, 0, fmt.Errorf("spectrum window has %d coefficients, want %d", len(coefficients), windowSize)
	}
	weights := make([]float32, len(order))
	uniform := true
	var sum float64
	for i, index := range order {
		if index >= windowSize {
			continue
		}
		weight := float32(coefficients[index])
		weights[i] = weight
		sum += float64(weight)
		uniform = uniform && weight == 1
	}
	if uniform {
		return nil, uniformGain, nil
	}
	gain := float32(1 / sum)
	if !(gain > 0) || math.IsInf(float64(gain), 1) {
		return nil, 0, fmt.Errorf("spectrum window sum %g cannot normalize amplitudes", sum)
	}
	return weights, gain, nil
}
