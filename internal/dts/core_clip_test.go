package dts

import "testing"

// Subband samples saturate at signed 24 bits in the floating path as well.
func TestCoreSubbandSamplesSaturate(t *testing.T) {
	if got := coreScalar(4000000, 2.5, false); got != 1<<23-1 {
		t.Fatalf("positive overflow = %g", got)
	}
	if got := coreScalar(-4000000, 2.5, false); got != -(1 << 23) {
		t.Fatalf("negative overflow = %g", got)
	}
	if got := coreScalar(3, 2.5, false); got != 7.5 {
		t.Fatalf("in range = %g", got)
	}
	var h coreChannelHistory
	samples := [][coreSubbands]float64{{1 << 23}, {1 << 23}, {1 << 23}, {1 << 23}}
	prediction := [coreSubbands][4]int16{{8192}}
	h.restore(samples, &prediction, 1)
	if samples[3][0] != 1<<23-1 {
		t.Fatalf("prediction overflow = %g", samples[3][0])
	}
}
