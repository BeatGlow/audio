package alac

import "math/bits"

const (
	riceEscape   = 9
	historyBits  = 9
	runThreshold = 128
	largestRun   = 65535
)

type riceState struct {
	history uint32
	factor  uint32
	limit   int
}

func (s riceState) parameter() int {
	return min(bits.Len32((s.history>>historyBits)+3)-1, s.limit)
}

func (s riceState) runParameter() int {
	// Zero history gives a Rice parameter of 8.
	return 8 - bits.Len32(s.history) + int((s.history+16)>>6)
}

func (s *riceState) update(value uint64, adjustment uint64) {
	if value > 65535 {
		s.history = 65535
		return
	}
	s.history += uint32(value+adjustment)*s.factor - (s.history*s.factor)>>historyBits
}

func (r *bitReader) rice(k, divisorBits, width int) uint64 {
	word := r.word()
	ones := bits.LeadingZeros64(^word)
	if ones >= riceEscape {
		r.skip(riceEscape + width)
		return word << riceEscape >> (64 - width)
	}

	used := ones + 1
	value := uint64(ones) * bitMask(divisorBits)
	if k > 1 {
		remainder := word << used >> (64 - k)
		used += k - 1
		if remainder >= 2 {
			used++
			value += remainder - 1
		}
	}
	r.skip(used)
	return value
}

func (w *bitWriter) rice(value uint64, k, width int) {
	divisor := bitMask(k)
	quotient, remainder := value/divisor, value%divisor
	if quotient >= riceEscape {
		w.write(bitMask(riceEscape)<<width|value, riceEscape+width)
		return
	}

	prefix := bitMask(int(quotient)) << 1
	prefixWidth := int(quotient) + 1
	if remainder == 0 {
		w.write(prefix<<(k-1), prefixWidth+k-1)
	} else {
		w.write(prefix<<k|(remainder+1), prefixWidth+k)
	}
}

func readResiduals(r *bitReader, output []int64, width int, state riceState) error {
	var adjustment uint64
	for i := 0; i < len(output); {
		k := state.parameter()
		code := r.rice(k, k, width)
		value := code + adjustment
		if r.err != nil {
			return r.err
		}
		if value > bitMask(width) {
			return ErrInvalidHeader
		}
		output[i] = int64(value>>1) ^ -int64(value&1)
		i++
		state.update(code, adjustment)
		adjustment = 0
		if state.history >= runThreshold || i == len(output) {
			continue
		}

		k = state.runParameter()
		run := int(r.rice(k, min(k, state.limit), 16))
		if r.err != nil {
			return r.err
		}
		if run > len(output)-i {
			return ErrSampleOverrun
		}
		clear(output[i : i+run])
		i += run
		if run < largestRun {
			adjustment = 1
		}
		state.history = 0
	}
	return nil
}

func writeResiduals(w *bitWriter, input []int64, width, limit int, state riceState) {
	var adjustment uint64
	for i := 0; i < len(input); {
		if w.pos >= limit {
			return
		}
		residual := input[i]
		value := uint64(residual<<1) ^ uint64(residual>>63)
		code := value - adjustment
		w.rice(code, state.parameter(), width)
		i++
		state.update(code, adjustment)
		adjustment = 0
		if state.history >= runThreshold || i == len(input) {
			continue
		}

		start := i
		for i < len(input) && input[i] == 0 {
			i++
		}
		w.rice(uint64(i-start), state.runParameter(), 16)
		state.history = 0
		adjustment = 1
	}
}
