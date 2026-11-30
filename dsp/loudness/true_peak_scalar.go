//go:build purego || !arm64

package loudness

import "math"

func interpolatedPeakScalar(samples []float64, coefficients *peakFIR) float64 {
	var peak float64
	for start, sample := range samples[peakTaps-1:] {
		history := (*[peakTaps]float64)(samples[start:])
		var phase0, phase1, phase2, phase3 float64
		for i, value := range history {
			tap := &coefficients[i]
			phase0 += value * tap[0]
			phase1 += value * tap[1]
			phase2 += value * tap[2]
			phase3 += value * tap[3]
		}
		peak = max(
			peak,
			math.Abs(sample),
			math.Abs(phase0),
			math.Abs(phase1),
			math.Abs(phase2),
			math.Abs(phase3),
		)
	}
	return peak
}
