//go:build purego || !arm64

package dsp

// dot2Scalar returns the dot products of x with a and with d in one pass
// over x.
func dot2Scalar(x, a, d []float32) (float32, float32) {
	a, d = a[:len(x)], d[:len(x)]
	var a0, a1, a2, a3, d0, d1, d2, d3 float32
	i := 0
	for ; i+4 <= len(x); i += 4 {
		x0, x1, x2, x3 := x[i], x[i+1], x[i+2], x[i+3]
		a0 += x0 * a[i]
		a1 += x1 * a[i+1]
		a2 += x2 * a[i+2]
		a3 += x3 * a[i+3]
		d0 += x0 * d[i]
		d1 += x1 * d[i+1]
		d2 += x2 * d[i+2]
		d3 += x3 * d[i+3]
	}
	for ; i < len(x); i++ {
		a0 += x[i] * a[i]
		d0 += x[i] * d[i]
	}
	return (a0 + a1) + (a2 + a3), (d0 + d1) + (d2 + d3)
}
