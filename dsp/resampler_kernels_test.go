package dsp

import (
	"math"
	"math/rand/v2"
	"testing"
)

// The kernels are checked against a plain sum in extended precision order:
// the exact dot product is a sum of float64 products, and every kernel
// stays within a few ulp of the sum of absolute terms.
func TestDotF64KernelsMatchSimpleSum(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, n := range []int{4, 8, 12, 16, 20, 52, 208, 212, 1792} {
		x, y, w := make([]float64, n+8), make([]float64, n+8), make([]float32, n)
		var wantX, wantY, scale float64
		for i := range w {
			x[i], y[i], w[i] = rng.Float64()*2-1, rng.Float64()*2-1, float32(rng.Float64()*2-1)
			wantX += x[i] * float64(w[i])
			wantY += y[i] * float64(w[i])
			scale += math.Abs(x[i] * float64(w[i]))
		}
		tol := 1e-14 * scale
		if got := dotF64(x, w); math.Abs(got-wantX) > tol {
			t.Errorf("dotF64 n=%d: got %v, want %v", n, got, wantX)
		}
		gotX, gotY := dot2F64(x, y, w, w)
		if math.Abs(gotX-wantX) > tol || math.Abs(gotY-wantY) > tol {
			t.Errorf("dot2F64 n=%d: got (%v, %v), want (%v, %v)", n, gotX, gotY, wantX, wantY)
		}
		if got := dotF64Scalar(x, w); math.Abs(got-wantX) > tol {
			t.Errorf("dotF64Scalar n=%d: got %v, want %v", n, got, wantX)
		}
		gotX, gotY = dot2F64Scalar(x, y, w)
		if math.Abs(gotX-wantX) > tol || math.Abs(gotY-wantY) > tol {
			t.Errorf("dot2F64Scalar n=%d: got (%v, %v), want (%v, %v)", n, gotX, gotY, wantX, wantY)
		}
	}
}

func TestDotF64W64KernelsMatchSimpleSum(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	for _, n := range []int{4, 8, 12, 20, 36, 208, 212} {
		x, y, w := make([]float64, n+8), make([]float64, n+8), make([]float64, n)
		var wantX, wantY, scale float64
		for i := range w {
			x[i], y[i], w[i] = rng.Float64()*2-1, rng.Float64()*2-1, rng.Float64()*2-1
			wantX += x[i] * w[i]
			wantY += y[i] * w[i]
			scale += math.Abs(x[i] * w[i])
		}
		tol := 1e-14 * scale
		if got := dotF64W64(x, w); math.Abs(got-wantX) > tol {
			t.Errorf("dotF64W64 n=%d: got %v, want %v", n, got, wantX)
		}
		gotX, gotY := dot2F64W64(x, y, w)
		if math.Abs(gotX-wantX) > tol || math.Abs(gotY-wantY) > tol {
			t.Errorf("dot2F64W64 n=%d: got (%v, %v), want (%v, %v)", n, gotX, gotY, wantX, wantY)
		}
		if got := dotScalarW64(x, w); math.Abs(got-wantX) > tol {
			t.Errorf("dotScalarW64 n=%d: got %v, want %v", n, got, wantX)
		}
		gotX, gotY = dot2ScalarW64(x, y, w)
		if math.Abs(gotX-wantX) > tol || math.Abs(gotY-wantY) > tol {
			t.Errorf("dot2ScalarW64 n=%d: got (%v, %v), want (%v, %v)", n, gotX, gotY, wantX, wantY)
		}
	}
}
