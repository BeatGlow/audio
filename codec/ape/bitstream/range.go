package bitstream

import (
	"io"
	"math"
	"math/bits"
	"sort"

	"github.com/BeatGlow/audio/codec/ape/header"
)

// APE stores the entropy stream most-significant byte first in little-endian
// words. A frame's seek entry can point to any byte within a word.
type apeBytes struct {
	data   []byte
	pos    int
	err    error
	window apeByteWindow
}

// A window keeps large archived frames from requiring an equally large
// allocation. The physical bytes are kept in little-endian word order.
type apeByteWindow struct {
	source  io.ReaderAt
	base    int64
	end     int64
	padded  int
	current int
}

func (b *apeBytes) next() uint32 {
	value := b.peek()
	if b.err == nil {
		b.pos++
	}
	return value
}

func (b *apeBytes) peek() uint32 {
	if b.err != nil {
		return 0
	}
	index := b.pos ^ 3
	if b.window.source == nil {
		if index < 0 || index >= len(b.data) {
			b.err = io.ErrUnexpectedEOF
			return 0
		}
		return uint32(b.data[index])
	}
	if index < 0 || index >= b.window.padded {
		b.err = io.ErrUnexpectedEOF
		return 0
	}
	offset := index - b.window.current
	if offset < 0 || offset >= len(b.data) {
		start := index / len(b.data) * len(b.data)
		readSize := int(min(int64(len(b.data)), max(0, b.window.end-int64(start))))
		if readSize != 0 {
			b.err = header.ReadAt(b.window.source, b.data[:readSize], b.window.base+int64(start))
			if b.err != nil {
				return 0
			}
		}
		clear(b.data[readSize:])
		b.window.current = start
		offset = index - start
	}
	return uint32(b.data[offset])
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

// Cumulative frequencies for the pre-3.99 overflow model. All remaining
// symbols after the final boundary are spaced one count apart.
var apeLegacyOverflowCDF = [...]uint32{
	0, 14824, 28224, 39348, 47855, 53994, 58171, 60926, 62682, 63786,
	64463, 64878, 65126, 65276, 65365, 65419, 65450, 65469, 65480,
	65487, 65491, 65493, 65494,
}

func (r *apeRange) overflow(cdf []uint32) uint32 {
	value, unit := r.scale(1 << 16)
	if value >= 1<<16 {
		if r.input.err == nil {
			r.input.err = errAPEFrame
		}
		return 0
	}
	start, frequency := value, uint32(1)
	symbol := value - (1<<16 - 64)
	if value < cdf[len(cdf)-1] {
		index := sort.Search(len(cdf), func(i int) bool { return cdf[i] > value })
		start = cdf[index-1]
		frequency = cdf[index] - start
		symbol = uint32(index - 1)
	}
	r.code -= start * unit
	r.width = frequency * unit
	return symbol
}

type apeEntropy struct {
	average uint32
	bits    uint
}

func (r *apeRange) residual(state *apeEntropy, version int, wide bool) int64 {
	if version < header.ModernVersion {
		return r.legacyResidual(state)
	}
	pivot := max(state.average>>5, 1)
	overflow, escaped := r.modernOverflow()
	if wide && escaped && overflow == 1 {
		// A wide residual can overflow the 32-bit quotient at the
		// running pivot. An escaped 1 switches this value to a fixed
		// pivot and introduces its real quotient.
		pivot = 1 << 15
		overflow, _ = r.modernOverflow()
	}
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
	return state.unfold(folded)
}

func (r *apeRange) modernOverflow() (uint32, bool) {
	symbol := r.overflow(apeOverflowCDF[:])
	if symbol == 63 {
		return r.digits(1<<16)<<16 | r.digits(1<<16), true
	}
	return symbol, false
}

func (r *apeRange) legacyResidual(state *apeEntropy) int64 {
	overflow := r.overflow(apeLegacyOverflowCDF[:])
	width := uint(0)
	if state.bits != 0 {
		width = state.bits - 1
	}
	if overflow == 63 {
		width = uint(r.digits(1 << 5))
		overflow = 0
	}
	base := r.digits(1 << min(width, 16))
	if width > 16 {
		base |= r.digits(1<<(width-16)) << 16
	}
	folded := uint64(overflow)<<width | uint64(base)
	if r.input.err != nil {
		return 0
	}
	if folded > math.MaxUint32 {
		r.input.err = errAPEFrame
		return 0
	}
	residual := state.unfold(folded)
	if state.bits != 0 && state.average < 1<<(state.bits+4) {
		state.bits--
	} else if state.bits < 27 && state.average >= 1<<(state.bits+5) {
		state.bits++
	}
	return residual
}

func (s *apeEntropy) unfold(folded uint64) int64 {
	s.average += uint32((folded+1)>>1) - ((s.average + 16) >> 5)
	if folded&1 != 0 {
		return int64((folded >> 1) + 1)
	}
	return -int64(folded >> 1)
}
