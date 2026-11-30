package loudness

import "math"

func scaleInt32Scalar(samples []int32, gain, lower, upper float64) {
	for i, sample := range samples {
		value := math.Round(float64(sample) * gain)
		samples[i] = int32(min(max(value, lower), upper))
	}
}
