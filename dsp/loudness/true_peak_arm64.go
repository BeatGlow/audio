//go:build !purego

package loudness

func interpolatedPeak(samples []float64, coefficients *peakFIR) float64 {
	return interpolatedPeakNEON(samples, coefficients)
}

//go:noescape
func interpolatedPeakNEON(samples []float64, coefficients *peakFIR) float64
