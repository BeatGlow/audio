//go:build purego || (!amd64 && !arm64)

package dsp

// dot2F32 returns the dot products of x with a and with d.
func dot2F32(x, a, d []float32) (float32, float32) {
	return dot2Scalar(x, a, d)
}
