package loudness

func scale32Scalar(samples []float32, gain float32) {
	for i, sample := range samples {
		samples[i] = sample * gain
	}
}

func scale64Scalar(samples []float64, gain float64) {
	for i, sample := range samples {
		samples[i] = sample * gain
	}
}
