//go:build purego || (!arm64 && !amd64)

package loudness

func scale32(samples []float32, gain float32) { scale32Scalar(samples, gain) }
func scale64(samples []float64, gain float64) { scale64Scalar(samples, gain) }

func scaleInt16(samples []int16, gain, lower, upper float64) {
	scaleInt16Scalar(samples, gain, lower, upper)
}

func scaleInt32(samples []int32, gain, lower, upper float64) {
	scaleInt32Scalar(samples, gain, lower, upper)
}
