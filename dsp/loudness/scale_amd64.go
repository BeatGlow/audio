//go:build !purego

package loudness

import "golang.org/x/sys/cpu"

func scale32(samples []float32, gain float32) {
	n := len(samples) &^ 15
	if n > 0 && cpu.X86.HasSSE3 {
		scale32SSE3(samples[:n], gain)
		scale32Scalar(samples[n:], gain)
		return
	}
	scale32Scalar(samples, gain)
}

func scale64(samples []float64, gain float64) {
	n := len(samples) &^ 7
	if n > 0 && cpu.X86.HasSSE3 {
		scale64SSE3(samples[:n], gain)
		scale64Scalar(samples[n:], gain)
		return
	}
	scale64Scalar(samples, gain)
}

func scaleInt32(samples []int32, gain, lower, upper float64) {
	n := len(samples) &^ 7
	if n > 0 && cpu.X86.HasSSE3 {
		scaleInt32SSE3(samples[:n], gain, lower, upper)
		scaleInt32Scalar(samples[n:], gain, lower, upper)
		return
	}
	scaleInt32Scalar(samples, gain, lower, upper)
}

func scaleInt16(samples []int16, gain, lower, upper float64) {
	n := len(samples) &^ 7
	if n > 0 && cpu.X86.HasSSE3 {
		scaleInt16SSE3(samples[:n], gain, lower, upper)
		scaleInt16Scalar(samples[n:], gain, lower, upper)
		return
	}
	scaleInt16Scalar(samples, gain, lower, upper)
}

//go:noescape
func scale32SSE3(samples []float32, gain float32)

//go:noescape
func scale64SSE3(samples []float64, gain float64)

//go:noescape
func scaleInt32SSE3(samples []int32, gain, lower, upper float64)

//go:noescape
func scaleInt16SSE3(samples []int16, gain, lower, upper float64)
