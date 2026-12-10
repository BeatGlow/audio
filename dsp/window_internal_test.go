package dsp

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/dsp/window"
)

// referenceWeights is an independent definition of the spectrum windows: the
// periodic cosine coefficients, evaluated in float64, rounded to float32, and
// summed in transform input order. A zero depth selects uniform weighting.
func referenceWeights(center, depth float64, order []int, windowSize int) ([]float32, float32) {
	if depth == 0 {
		return nil, 1 / float32(windowSize)
	}
	weights := make([]float32, len(order))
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

func TestSpectrumWindowsAreBitExact(t *testing.T) {
	sizes := [][2]int{{4, 8}, {5, 8}, {7, 16}, {441, 512}, {480, 1024}, {1000, 4096}, {4095, 4096}, {30000, 65536}}
	for size := 4; size <= 65536; size *= 2 {
		sizes = append(sizes, [2]int{size, size})
	}
	random := rand.New(rand.NewPCG(31415, 27183))
	src := make([]Stereo, 65536)
	for i := range src {
		src[i] = Stereo{random.Float32()*2 - 1, random.Float32()*2 - 1}
	}
	for _, tc := range []struct {
		name          string
		window        window.GeneratorFunc
		center, depth float64
	}{
		{
			"PeriodicHann",
			window.PeriodicHann,
			0.5,
			0.5,
		},
		{
			"PeriodicHamming",
			window.PeriodicHamming,
			0.54,
			0.46,
		},
		{
			"Rectangular",
			window.Rectangular,
			1,
			0,
		},
		{
			"nil",
			nil,
			1,
			0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range sizes {
				inputSize, transformSize := size[0], size[1]
				analyzer, err := NewZeroPaddedSpectrumAnalyzer(inputSize, transformSize, tc.window)
				if err != nil {
					t.Fatal(err)
				}
				weights, gain := referenceWeights(tc.center, tc.depth, analyzer.bitReverse, inputSize)
				if (analyzer.weights == nil) != (weights == nil) || !equalBits(analyzer.weights, weights) {
					t.Fatalf("%d/%d weights differ from the reference", inputSize, transformSize)
				}
				if math.Float32bits(analyzer.windowGain) != math.Float32bits(gain) {
					t.Fatalf("%d/%d gain = %g, want %g", inputSize, transformSize, analyzer.windowGain, gain)
				}

				bins := transformSize/2 + 1
				left, right := make([]float32, bins), make([]float32, bins)
				analyzer.Spectrum(left, right, src[:inputSize])
				analyzer.weights, analyzer.windowGain = weights, gain
				wantLeft, wantRight := make([]float32, bins), make([]float32, bins)
				analyzer.Spectrum(wantLeft, wantRight, src[:inputSize])
				if !equalBits(left, wantLeft) || !equalBits(right, wantRight) {
					t.Fatalf("%d/%d spectrum differs from the reference", inputSize, transformSize)
				}
			}
		})
	}
}

// The window kernel performs one rounded multiplication per value, so every
// backend must match scalar Go exactly.
func TestApplyWindowMatchesScalar(t *testing.T) {
	for _, size := range []int{4, 8, 64, 4096} {
		analyzer, err := NewSpectrumAnalyzer(size, window.PeriodicHamming)
		if err != nil {
			t.Fatal(err)
		}
		src := make([]Stereo, size)
		for i := range src {
			src[i] = Stereo{float32(math.Sin(float64(i))), float32(math.Cos(float64(3 * i)))}
		}
		wantReal, wantImag := make([]float32, size), make([]float32, size)
		for i, index := range analyzer.bitReverse {
			wantReal[i] = src[index][0] * analyzer.weights[i]
			wantImag[i] = src[index][1] * analyzer.weights[i]
		}
		applyWindow(analyzer.real, analyzer.imag, src, analyzer.weights, analyzer.bitReverse)
		if !equalBits(analyzer.real, wantReal) || !equalBits(analyzer.imag, wantImag) {
			t.Fatalf("%d frames differ from scalar weighting", size)
		}
	}
}

func equalBits(a, b []float32) bool {
	return slices.EqualFunc(a, b, func(x, y float32) bool {
		return math.Float32bits(x) == math.Float32bits(y)
	})
}
