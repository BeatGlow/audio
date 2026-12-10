//go:build !purego

package dsp

import "golang.org/x/sys/cpu"

//go:noescape
func dot2FMA(x, a, d *float32, n int, out *[2]float32)

// dot2F32 returns the dot products of x with a and with d. The length of x
// must be a multiple of four.
func dot2F32(x, a, d []float32) (float32, float32) {
	if !cpu.X86.HasAVX2 || !cpu.X86.HasFMA {
		return dot2Scalar(x, a, d)
	}
	n := len(x) &^ 3
	var out [2]float32
	if n > 0 {
		dot2FMA(&x[0], &a[0], &d[0], n, &out)
	}
	return out[0], out[1]
}
