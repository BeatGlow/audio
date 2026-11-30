//go:build purego || (!arm64 && !amd64)

package loudness

func interpolatedPeak(samples []float64, coefficients *peakFIR) float64 {
	return interpolatedPeakScalar(samples, coefficients)
}
