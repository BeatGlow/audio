//go:build !purego

package dsp

//go:noescape
func dotNEON(x *float64, w *float32, n int, out *float64)

//go:noescape
func dot2NEON64(x, y *float64, w, next *float32, n int, out *[2]float64)

// dotF64 returns the dot product of x with w. The length of w must be a
// multiple of four and x at least as long.
func dotF64(x []float64, w []float32) float64 {
	n := len(w) &^ 3
	if n == 0 {
		return 0
	}
	_ = x[n-1]
	var out float64
	dotNEON(&x[0], &w[0], n, &out)
	return out
}

// dot2F64 returns the dot products of x and of y with w. The length of w must
// be a multiple of four and x and y at least as long. It prefetches next,
// which must be as long as w.
func dot2F64(x, y []float64, w, next []float32) (float64, float64) {
	n := len(w) &^ 3
	if n == 0 {
		return 0, 0
	}
	_, _ = x[n-1], y[n-1]
	var out [2]float64
	dot2NEON64(&x[0], &y[0], &w[0], &next[0], n, &out)
	return out[0], out[1]
}
