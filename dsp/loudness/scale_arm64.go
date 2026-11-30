//go:build !purego

package loudness

// A scalar loop is faster for tiny buffers on the measured ARM64 target.
const neonMinSamples = 32

func scale32(samples []float32, gain float32) {
	if len(samples) < neonMinSamples {
		scale32Scalar(samples, gain)
		return
	}
	n := len(samples) &^ 15
	scale32NEON(samples[:n], gain)
	scale32Scalar(samples[n:], gain)
}

func scale64(samples []float64, gain float64) {
	if len(samples) < neonMinSamples {
		scale64Scalar(samples, gain)
		return
	}
	n := len(samples) &^ 7
	scale64NEON(samples[:n], gain)
	scale64Scalar(samples[n:], gain)
}

func scaleInt32(samples []int32, gain, lower, upper float64) {
	if len(samples) < neonMinSamples {
		scaleInt32Scalar(samples, gain, lower, upper)
		return
	}
	n := len(samples) &^ 3
	scaleInt32NEON(samples[:n], gain, lower, upper)
	scaleInt32Scalar(samples[n:], gain, lower, upper)
}

func scaleInt16(samples []int16, gain, lower, upper float64) {
	if len(samples) < neonMinSamples {
		scaleInt16Scalar(samples, gain, lower, upper)
		return
	}
	n := len(samples) &^ 7
	scaleInt16NEON(samples[:n], gain, lower, upper)
	scaleInt16Scalar(samples[n:], gain, lower, upper)
}

//go:noescape
func scale32NEON(samples []float32, gain float32)

//go:noescape
func scale64NEON(samples []float64, gain float64)

//go:noescape
func scaleInt32NEON(samples []int32, gain, lower, upper float64)

//go:noescape
func scaleInt16NEON(samples []int16, gain, lower, upper float64)
