// Package dsp analyzes, mixes and resamples PCM.
//
// Use [NewSpectrumAnalyzer] for stereo amplitude spectra, [NewDecimator] to reduce
// the sample rate of stereo PCM, and [NewPlanarResampler] to change the rate of
// channel planes.
package dsp

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio/dsp/window"
)

// Stereo holds one normalized floating-point PCM frame in left, right order.
type Stereo [2]float32

// SpectrumAnalyzer computes a one-sided amplitude spectrum for each channel of
// stereo PCM. It owns reusable work buffers. Use one analyzer per concurrent
// caller.
// Float32 keeps buffer traffic and SIMD lane width small while preserving
// amplitude precision well below the visualizers' -60 dB display floor.
type SpectrumAnalyzer struct {
	real, imag []float32
	bitReverse []int
	inputSize  int
	padded     []Stereo
	weights    []float32 // Nil for uniform weighting.
	windowGain float32
	stages     []twiddles
}

type twiddles struct {
	real, imag []float32
}

// NewSpectrumAnalyzer prepares a transform of size samples. Size must be a power
// of two from 4 through 65536.
//
// The constructor calls w once with size and copies the coefficients as float32
// values. The window must have one coefficient per sample, with a positive sum
// whose reciprocal is a finite float32. Magnitudes are normalized by that sum.
// A nil w selects uniform weighting, the same as [window.Rectangular].
// [window.PeriodicHann] and [window.PeriodicHamming] suit spectrum analysis.
func NewSpectrumAnalyzer(size int, w window.GeneratorFunc) (*SpectrumAnalyzer, error) {
	return newSpectrumAnalyzer(size, size, w)
}

// NewZeroPaddedSpectrumAnalyzer prepares a transform that zero-pads inputSize
// samples to transformSize before applying the transform. The transform size
// must be a power of two from 4 through 65536, and inputSize must be from 4
// through transformSize.
//
// The window w covers only the input samples: the constructor calls it with
// inputSize. Its requirements and nil behavior match [NewSpectrumAnalyzer].
func NewZeroPaddedSpectrumAnalyzer(
	inputSize, transformSize int, w window.GeneratorFunc,
) (*SpectrumAnalyzer, error) {
	return newSpectrumAnalyzer(inputSize, transformSize, w)
}

func newSpectrumAnalyzer(inputSize, transformSize int, w window.GeneratorFunc) (*SpectrumAnalyzer, error) {
	if inputSize < 4 || inputSize > transformSize {
		return nil, fmt.Errorf(
			"spectrum input size %d must be from 4 through transform size %d", inputSize, transformSize,
		)
	}
	if transformSize < 4 || transformSize > 65536 || transformSize&(transformSize-1) != 0 {
		return nil, fmt.Errorf("spectrum transform size %d must be a power of two from 4 through 65536", transformSize)
	}
	analyzer := &SpectrumAnalyzer{
		real:       make([]float32, transformSize),
		imag:       make([]float32, transformSize),
		bitReverse: make([]int, transformSize),
		inputSize:  inputSize,
	}
	if inputSize < transformSize {
		analyzer.padded = make([]Stereo, transformSize)
	}
	for i := range transformSize {
		analyzer.bitReverse[i] = (analyzer.bitReverse[i/2] >> 1) | (i%2)*(transformSize/2)
	}
	var err error
	analyzer.weights, analyzer.windowGain, err = windowWeights(w, analyzer.bitReverse, inputSize)
	if err != nil {
		return nil, err
	}
	for half := 4; half < transformSize; half *= 2 {
		stage := twiddles{
			real: make([]float32, half),
			imag: make([]float32, half),
		}
		for j := range half {
			sin, cos := math.Sincos(-math.Pi * float64(j) / float64(half))
			stage.real[j], stage.imag[j] = float32(cos), float32(sin)
		}
		analyzer.stages = append(analyzer.stages, stage)
	}
	return analyzer, nil
}

// Spectrum writes linear amplitude magnitudes, from DC through transform
// Nyquist, into dstL and dstR. A full-scale sine centered on an input-window
// frequency bin has amplitude 1. Zero-padded transforms sample the windowed
// spectrum more densely without changing its true resolution. The input must
// contain exactly the configured input size in frames and each distinct
// destination must have at least transformSize/2+1 bins. Spectrum panics if
// src or a destination has the wrong length and allocates no buffers.
func (a *SpectrumAnalyzer) Spectrum(dstL, dstR []float32, src []Stereo) {
	size := len(a.real)
	bins := size/2 + 1
	if len(src) != a.inputSize || len(dstL) < bins || len(dstR) < bins {
		panic("dsp: invalid spectrum buffer size")
	}
	if a.padded != nil {
		copy(a.padded, src)
		src = a.padded
	}
	// Treat L and R as the real and imaginary parts of a single complex FFT.
	if a.weights != nil {
		applyWindow(a.real, a.imag, src, a.weights, a.bitReverse)
	} else {
		for i, index := range a.bitReverse {
			a.real[i], a.imag[i] = src[index][0], src[index][1]
		}
	}
	firstTwoStages(a.real, a.imag)
	for _, stage := range a.stages {
		half := len(stage.real)
		for base := 0; base < size; base += 2 * half {
			middle := base + half
			end := middle + half
			butterflies(
				a.real[base:middle],
				a.imag[base:middle],
				a.real[middle:end],
				a.imag[middle:end],
				stage.real,
				stage.imag,
			)
		}
	}

	// For real inputs, the negative-frequency bins are conjugates. Combining
	// each pair recovers both channels and applies the one-sided scale.
	dstL[0] = abs(a.real[0]) * a.windowGain
	dstR[0] = abs(a.imag[0]) * a.windowGain
	spectrumMagnitudes(dstL, dstR, a.real, a.imag, a.windowGain)
	dstL[size/2] = abs(a.real[size/2]) * a.windowGain
	dstR[size/2] = abs(a.imag[size/2]) * a.windowGain
}

// The first two stages have twiddles 1 and -i. Complete each
// four-sample group together using additions and sign changes.
func firstTwoStages(real, imag []float32) {
	for index := 0; index < len(real); index += 4 {
		r := real[index : index+4]
		i := imag[index : index+4]
		sumR0, sumR1 := r[0]+r[1], r[2]+r[3]
		sumI0, sumI1 := i[0]+i[1], i[2]+i[3]
		diffR0, diffR1 := r[0]-r[1], r[2]-r[3]
		diffI0, diffI1 := i[0]-i[1], i[2]-i[3]
		r[0], r[2] = sumR0+sumR1, sumR0-sumR1
		i[0], i[2] = sumI0+sumI1, sumI0-sumI1
		r[1], r[3] = diffR0+diffI1, diffR0-diffI1
		i[1], i[3] = diffI0-diffR1, diffI0+diffR1
	}
}

func abs(value float32) float32 {
	return float32(math.Abs(float64(value)))
}
