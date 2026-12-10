package synth

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// rmsSegments is the number of equal segments a render is split into for
// [checkRMS].
const rmsSegments = 8

// rmsTolerance is the relative difference allowed per segment. Rounding
// differs between architectures (fused multiply-add on arm64), which moves
// the RMS by far less than this; any change to gain, pitch, timing or notes
// moves it by much more.
const rmsTolerance = 1e-4

// segmentRMS returns the RMS of each of rmsSegments equal parts of x.
func segmentRMS(x []float32) []float64 {
	out := make([]float64, rmsSegments)
	n := len(x) / rmsSegments
	for s := range out {
		var sum float64
		for _, v := range x[s*n : (s+1)*n] {
			sum += float64(v) * float64(v)
		}
		out[s] = math.Sqrt(sum / float64(n))
	}
	return out
}

// checkRMS fails t when a segment RMS of x differs from want by more than
// rmsTolerance, relative to the larger of the two. Below -60 dBFS the
// difference is measured against 1e-3, so the near-silent tail of a release
// is compared absolutely.
func checkRMS(t *testing.T, x []float32, want []float64) {
	t.Helper()
	got := segmentRMS(x)
	worst := math.Inf(1)
	if len(want) == len(got) {
		worst = 0
	}
	for i := range want[:min(len(want), len(got))] {
		d := math.Abs(got[i]-want[i]) / math.Max(math.Max(got[i], want[i]), 1e-3)
		if len(want) == len(got) {
			worst = math.Max(worst, d)
		}
	}
	t.Logf("largest relative RMS difference %.2g", worst)
	if worst > rmsTolerance {
		var b strings.Builder
		for _, v := range got {
			fmt.Fprintf(&b, "%.9g, ", v)
		}
		t.Errorf("segment RMS changed by %.2g: got {%s}", worst, strings.TrimSuffix(b.String(), ", "))
	}
}
