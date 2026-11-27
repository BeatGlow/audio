package dts

import "math"

// Fixed-point primary-channel window, driven by integer modulation samples.
type fixedCoreWindow struct {
	history [16][coreSubbands]int32
	pending [coreSubbands]int64
	current int
}

var coreFixedNonPerfectFIR = func() [512]int32 {
	var window [512]int32
	const gain = float64(float32(math.Sqrt2 * 128))
	for i, sample := range coreNonPerfectFIR {
		window[i] = int32(math.Floor(sample*gain*(1<<21) + .5))
	}
	return window
}()

func (q *fixedCoreWindow) synthesize(modulation *[coreSubbands]int32, dst *[coreSubbands]int32, window *[512]int32) {
	q.history[q.current] = *modulation
	for i := range coreSubbands {
		var current, pending int64
		for pair := range 8 {
			block := &q.history[(q.current+2*pair)&15]
			a, b := int64(block[i]), int64(block[31-i])
			tap := 64*pair + i
			current += (a - b) * int64(window[tap])
			pending -= (a + b) * int64(window[tap+32])
		}
		dst[i] = clipCoreSample(q.pending[i] + ((current + (1 << 20)) >> 21))
		q.pending[i] = (pending + (1 << 20)) >> 21
	}
	q.current = (q.current - 1) & 15
}
