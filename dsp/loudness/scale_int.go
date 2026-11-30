package loudness

import "math"

func scaleInt16Scalar(samples []int16, gain, lower, upper float64) {
	for i, sample := range samples {
		value := math.Round(float64(sample) * gain)
		samples[i] = int16(min(max(value, lower), upper))
	}
}

func scaleInt32Scalar(samples []int32, gain, lower, upper float64) {
	for i, sample := range samples {
		value := math.Round(float64(sample) * gain)
		samples[i] = int32(min(max(value, lower), upper))
	}
}
