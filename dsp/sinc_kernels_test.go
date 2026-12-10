package dsp

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestDot2F32MatchesScalarReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{4, 8, 12, 16, 20, 28, 36, 64, 236, 460} {
		x, a, d := make([]float32, n), make([]float32, n), make([]float32, n)
		var wantA, wantD, scale float64
		for i := range x {
			x[i], a[i], d[i] = rng.Float32()*2-1, rng.Float32()*2-1, rng.Float32()*2-1
			wantA += float64(x[i]) * float64(a[i])
			wantD += float64(x[i]) * float64(d[i])
			scale += math.Abs(float64(x[i]) * float64(a[i]))
		}
		gotA, gotD := dot2F32(x, a, d)
		tol := 1e-6 * scale
		if math.Abs(float64(gotA)-wantA) > tol || math.Abs(float64(gotD)-wantD) > tol {
			t.Errorf("n=%d: got (%v, %v), want (%v, %v)", n, gotA, gotD, wantA, wantD)
		}
	}
}
