package resample

// WeightOne is the fixed-point weight of unity gain in [Resampler.ProcessWeighted].
const WeightOne = 1 << weightBits

const weightBits = 12

// Weight converts a gain to a fixed-point weight for ProcessWeighted.
func Weight(gain float64) int32 {
	if gain <= 0 {
		return 0
	}
	return int32(gain*WeightOne + 0.5)
}

// ProcessWeighted is [Resampler.Process] for the sum of the chip streams in
// srcs, each scaled by the matching weight of weights (see [Weight]). The
// weighted sum is formed in 32-bit fixed point and rounded to the nearest
// integer, so a single chip at WeightOne passes unchanged. A weight of zero
// skips its chip. The sum of the weighted samples must stay within the int32
// range: with weights adding up to four, samples up to 2^17 are safe.
//
// Process and ProcessWeighted share the filter state; a Resampler used with
// one should not switch to the other except after Reset.
func (r *Resampler) ProcessWeighted(dst []float32, weights []int32, srcs ...[]int32) []float32 {
	if len(weights) != len(srcs) {
		panic("resample: weights and chip streams differ in count")
	}
	if len(srcs) == 0 {
		return dst
	}
	n := len(srcs[0])
	for _, s := range srcs[1:] {
		if len(s) != n {
			panic("resample: chip streams differ in length")
		}
	}
	// One chip at unity needs no mixing at all.
	only := -1
	for i, w := range weights {
		if w == 0 {
			continue
		}
		if only >= 0 || w != WeightOne {
			only = -2
			break
		}
		only = i
	}
	if only == -1 {
		only = 0
		srcs = [][]int32{make([]int32, n)}
	}
	for start := 0; start < n; start += block {
		end := min(start+block, n)
		var in []int32
		if only >= 0 {
			in = srcs[only][start:end]
		} else {
			if cap(r.mix) < block {
				r.mix = make([]int32, block)
			}
			in = r.mix[:end-start]
			clear(in)
			for c, s := range srcs {
				w := weights[c]
				if w == 0 {
					continue
				}
				for i, x := range s[start:end] {
					in[i] += x * w
				}
			}
			for i, x := range in {
				in[i] = (x + WeightOne/2) >> weightBits
			}
		}
		r.mid = r.cic.Process(r.mid[:0], in)
		dst = r.sinc.Append(dst, r.mid)
	}
	return dst
}
