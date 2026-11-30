package codec

import (
	"io"
	"math"
	"math/bits"
	"sort"
)

// APE stores the entropy stream most-significant byte first in little-endian
// words. A frame's seek entry can point to any byte within a word.
type apeBytes struct {
	data []byte
	pos  int
	err  error
}

func (b *apeBytes) next() uint32 {
	if b.pos >= len(b.data) {
		b.err = io.ErrUnexpectedEOF
		return 0
	}
	index := b.pos ^ 3
	b.pos++
	return uint32(b.data[index])
}

func (b *apeBytes) word() uint32 {
	var word uint32
	for range 4 {
		word = word<<8 | b.next()
	}
	return word
}

type apeRange struct {
	input *apeBytes
	width uint32
	code  uint32
	carry uint32
}

func startAPERange(input *apeBytes) apeRange {
	input.next() // Structural byte preceding the range-coded payload.
	first := input.next()
	return apeRange{input: input, width: 1 << 7, code: first >> 1, carry: first & 1}
}

func (r *apeRange) scale(radix uint32) (uint32, uint32) {
	if r.input.err != nil {
		return radix, 0
	}
	for r.width <= 1<<23 {
		next := r.input.next()
		if r.input.err != nil {
			return radix, 0
		}
		r.code = r.code<<8 | r.carry<<7 | next>>1
		r.carry = next & 1
		r.width <<= 8
	}
	unit := r.width / radix
	return r.code / unit, unit
}

func (r *apeRange) digits(radix uint32) uint32 {
	digit, unit := r.scale(radix)
	if digit >= radix {
		if r.input.err == nil {
			r.input.err = errAPEFrame
		}
		return 0
	}
	r.code -= digit * unit
	r.width = unit
	return digit
}

// Cumulative frequencies of overflow symbols 0 through 18 in APE 3.99.
// Symbols 19 through 63 each have frequency one.
var apeOverflowCDF = [...]uint32{
	0, 19578, 36160, 48417, 56323, 60899, 63265, 64435, 64971, 65232,
	65351, 65416, 65447, 65466, 65476, 65482, 65485, 65488, 65490, 65491,
}

func (r *apeRange) overflow() uint32 {
	value, unit := r.scale(1 << 16)
	if value >= 1<<16 {
		if r.input.err == nil {
			r.input.err = errAPEFrame
		}
		return 0
	}
	var start, frequency, symbol uint32
	if value >= apeOverflowCDF[len(apeOverflowCDF)-1] {
		start, frequency = value, 1
		symbol = value - (1<<16 - 64)
	} else {
		index := sort.Search(len(apeOverflowCDF), func(i int) bool {
			return apeOverflowCDF[i] > value
		})
		start = apeOverflowCDF[index-1]
		frequency = apeOverflowCDF[index] - start
		symbol = uint32(index - 1)
	}
	r.code -= start * unit
	r.width = frequency * unit
	if symbol == 63 {
		return r.digits(1<<16)<<16 | r.digits(1<<16)
	}
	return symbol
}

func (r *apeRange) residual(average *uint32, wide bool) int64 {
	pivot := max(*average>>5, 1)
	overflow := r.overflow()
	var base uint32
	if pivot < 1<<16 {
		base = r.digits(pivot)
	} else {
		split := uint32(1) << (bits.Len32(pivot) - 16)
		base = r.digits(pivot/split+1)*split + r.digits(split)
	}
	if r.input.err != nil {
		return 0
	}
	folded := uint64(overflow)*uint64(pivot) + uint64(base)
	if base >= pivot || !wide && folded > math.MaxUint32 {
		r.input.err = errAPEFrame
		return 0
	}
	*average += uint32((folded+1)>>1) - ((*average + 16) >> 5)
	if folded&1 != 0 {
		return int64((folded >> 1) + 1)
	}
	return -int64(folded >> 1)
}
