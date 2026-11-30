//go:build !purego

package loudness

import "golang.org/x/sys/cpu"

func interpolatedPeak(samples []float64, coefficients *peakFIR) float64 {
	if cpu.X86.HasSSE3 {
		return interpolatedPeakSSE3(samples, coefficients)
	}
	return interpolatedPeakScalar(samples, coefficients)
}

//go:noescape
func interpolatedPeakSSE3(samples []float64, coefficients *peakFIR) float64
