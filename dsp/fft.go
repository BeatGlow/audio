// Package dsp analyzes, mixes, and resamples PCM. Use [NewFFT] for stereo
// amplitude spectra, [NewDecimator] to reduce the sample rate of stereo PCM,
// and [NewPlanarResampler] to change the rate of channel planes.
package dsp

import (
	"fmt"
	"math"
)

// Stereo holds one normalized floating-point PCM frame in left, right order.
type Stereo [2]float32

// FFT computes a one-sided amplitude spectrum for each channel of stereo PCM.
// It owns reusable work buffers. Use one FFT per concurrent caller.
// Float32 keeps buffer traffic and SIMD lane width small while preserving
// amplitude precision well below the visualizers' -60 dB display floor.
type FFT struct {
	real, imag []float32
	bitReverse []int
	inputSize  int
	padded     []Stereo
	window     Window
	weights    []float32
	windowGain float32
	stages     []twiddles
}

type twiddles struct {
	real, imag []float32
}

// NewFFT prepares a transform of size samples. Size must be a power of two
// from 4 through 65536.
func NewFFT(size int, window Window) (*FFT, error) {
	return newFFT(size, size, window)
}

// NewZeroPaddedFFT prepares a transform that zero-pads inputSize samples to
// transformSize before applying the transform. The transform size must be a
// power of two, and inputSize must be between 4 and transformSize. The selected
// window covers only the input samples; magnitudes are normalized by its sum.
func NewZeroPaddedFFT(inputSize, transformSize int, window Window) (*FFT, error) {
	return newFFT(inputSize, transformSize, window)
}

func newFFT(inputSize, transformSize int, window Window) (*FFT, error) {
	if inputSize < 4 || inputSize > transformSize {
		return nil, fmt.Errorf("FFT input size %d must be from 4 through transform size %d", inputSize, transformSize)
	}
	if transformSize < 4 || transformSize > 65536 || transformSize&(transformSize-1) != 0 {
		return nil, fmt.Errorf("FFT transform size %d must be a power of two from 4 through 65536", transformSize)
	}
	if window != Hann && window != Rectangular && window != Hamming {
		return nil, fmt.Errorf("unknown FFT window %d", window)
	}
	fft := &FFT{
		real:       make([]float32, transformSize),
		imag:       make([]float32, transformSize),
		bitReverse: make([]int, transformSize),
		inputSize:  inputSize,
		window:     window,
	}
	if inputSize < transformSize {
		fft.padded = make([]Stereo, transformSize)
	}
	for i := range transformSize {
		fft.bitReverse[i] = (fft.bitReverse[i/2] >> 1) | (i%2)*(transformSize/2)
	}
	fft.weights, fft.windowGain = windowWeights(window, fft.bitReverse, inputSize)
	for half := 4; half < transformSize; half *= 2 {
		stage := twiddles{
			real: make([]float32, half),
			imag: make([]float32, half),
		}
		for j := range half {
			sin, cos := math.Sincos(-math.Pi * float64(j) / float64(half))
			stage.real[j], stage.imag[j] = float32(cos), float32(sin)
		}
		fft.stages = append(fft.stages, stage)
	}
	return fft, nil
}

// Spectrum writes linear amplitude magnitudes, from DC through transform
// Nyquist, into dstL and dstR. A full-scale sine centered on an input-window
// frequency bin has amplitude 1. Zero-padded transforms sample the windowed
// spectrum more densely without changing its true resolution. The input must
// contain exactly the configured input size in frames and each distinct
// destination must have at least transformSize/2+1 bins. Spectrum allocates
// no buffers.
func (f *FFT) Spectrum(dstL, dstR []float32, src []Stereo) {
	size := len(f.real)
	bins := size/2 + 1
	if len(src) != f.inputSize || len(dstL) < bins || len(dstR) < bins {
		panic("dsp: invalid FFT buffer size")
	}
	if f.padded != nil {
		copy(f.padded, src)
		src = f.padded
	}
	// Treat L and R as the real and imaginary parts of a single complex FFT.
	switch f.window {
	case Hann, Hamming:
		applyWindow(f.real, f.imag, src, f.weights, f.bitReverse)
	case Rectangular:
		for i, index := range f.bitReverse {
			f.real[i], f.imag[i] = src[index][0], src[index][1]
		}
	}
	firstTwoStages(f.real, f.imag)
	for _, stage := range f.stages {
		half := len(stage.real)
		for base := 0; base < size; base += 2 * half {
			middle := base + half
			end := middle + half
			butterflies(
				f.real[base:middle],
				f.imag[base:middle],
				f.real[middle:end],
				f.imag[middle:end],
				stage.real,
				stage.imag,
			)
		}
	}

	// For real inputs, the negative-frequency bins are conjugates. Combining
	// each pair recovers both channels and applies the one-sided scale.
	dstL[0] = abs(f.real[0]) * f.windowGain
	dstR[0] = abs(f.imag[0]) * f.windowGain
	spectrumMagnitudes(dstL, dstR, f.real, f.imag, f.windowGain)
	dstL[size/2] = abs(f.real[size/2]) * f.windowGain
	dstR[size/2] = abs(f.imag[size/2]) * f.windowGain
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
