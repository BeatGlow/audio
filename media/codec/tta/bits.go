package tta

import (
	"encoding/binary"
	"math/bits"
)

// The TTA bit stream packs bits least significant first. A value is a run of
// one bits ended by a zero bit, then the low bits of the remainder.

// bitReader reads a frame's bit stream.
type bitReader struct {
	data  []byte
	pos   int    // Next byte to load.
	cache uint64 // Unread bits, next bit at bit 0.
	n     uint   // Valid bits in cache.
	over  bool   // Read past the end.
}

func (r *bitReader) reset(data []byte) {
	*r = bitReader{data: data}
}

// fill tops the cache up to at least 56 bits, or to the end of the data.
func (r *bitReader) fill() {
	if r.pos+8 <= len(r.data) {
		// Load eight bytes and count only the whole bytes that fit. The
		// bits past them are loaded again by the next call, and are the
		// same.
		r.cache |= binary.LittleEndian.Uint64(r.data[r.pos:]) << r.n
		r.pos += int((63 - r.n) >> 3)
		r.n |= 56
		return
	}
	for r.n <= 56 && r.pos < len(r.data) {
		r.cache |= uint64(r.data[r.pos]) << r.n
		r.pos++
		r.n += 8
	}
}

// unarySlow reads the run of one bits before a zero bit when it is longer
// than the cache, which the decoder checks first inline.
func (r *bitReader) unarySlow() uint32 {
	var count uint32
	for {
		if r.n == 0 {
			r.fill()
			if r.n == 0 {
				r.over = true
				return count
			}
		}
		ones := uint(bits.TrailingZeros64(^r.cache))
		if ones < r.n {
			r.cache >>= ones + 1
			r.n -= ones + 1
			return count + uint32(ones)
		}
		count += uint32(r.n)
		r.cache, r.n = 0, 0
	}
}

// consumed returns the number of bits read so far.
func (r *bitReader) consumed() int { return r.pos*8 - int(r.n) }

// bitWriter writes a frame's bit stream.
type bitWriter struct {
	out   []byte
	cache uint64
	n     uint
}

func (w *bitWriter) reset(out []byte) { *w = bitWriter{out: out} }

// put writes the low k bits of v, with k at most 32.
func (w *bitWriter) put(v uint32, k uint) {
	w.cache |= uint64(v) << w.n
	w.n += k
	if w.n >= 32 {
		w.out = binary.LittleEndian.AppendUint32(w.out, uint32(w.cache))
		w.cache >>= 32
		w.n -= 32
	}
}

// ones writes count one bits and a zero bit.
func (w *bitWriter) ones(count uint32) {
	for count >= 32 {
		w.put(0xffffffff, 32)
		count -= 32
	}
	w.put(1<<count-1, uint(count)+1)
}

// finish pads the last byte with zero bits and returns the bytes.
func (w *bitWriter) finish() []byte {
	for w.n > 0 {
		w.out = append(w.out, byte(w.cache))
		w.cache >>= 8
		w.n -= min(w.n, 8)
	}
	return w.out
}
