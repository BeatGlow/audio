//go:build (!amd64 && !arm64) || purego

package dsp

func hann(real, imag []float32, src []Stereo, weights []float32, order []int) {
	for i, index := range order {
		frame, weight := src[index], weights[i]
		real[i], imag[i] = frame[0]*weight, frame[1]*weight
	}
}

func hamming(real, imag []float32, src []Stereo, weights []float32, order []int) {
	for i, index := range order {
		frame, weight := src[index], weights[i]
		real[i], imag[i] = frame[0]*weight, frame[1]*weight
	}
}
