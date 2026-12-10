//go:build !purego

package dsp

//go:noescape
func dot2NEON(x, a, d *float32, n int, out *[2]float32)

// dot2F32 returns the dot products of x with a and with d. The length of x
// must be a multiple of four.
func dot2F32(x, a, d []float32) (float32, float32) {
	n := len(x) &^ 3
	var out [2]float32
	if n > 0 {
		dot2NEON(&x[0], &a[0], &d[0], n, &out)
	}
	return out[0], out[1]
}
