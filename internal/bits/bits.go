// Package bits reads big-endian (most significant bit first) bit fields from
// a byte slice. Every codec that parses a bitstream of this kind uses
// Reader.
//
// # Error handling
//
// Reader latches errors. A read that does not fit in the readable bits, or
// whose width is out of range, sets Err to io.ErrUnexpectedEOF, consumes
// nothing and returns zero. Every later read, skip and align is a no-op that
// returns zero. Callers decode a whole syntax element and test Err once, or
// test it where a decoded value would otherwise steer a loop. Callers that
// need to report their own format error set Err themselves when it is nil.
//
// Pos, End and Err are exported because decoders move the position (to
// resynchronize after a skipped field), narrow the readable window and
// record their own syntax errors. Callers keep 0 <= Pos <= End <=
// 8*len(Data).
package bits

import (
	"encoding/binary"
	"io"
)

// Reader reads bit fields most significant bit first.
type Reader struct {
	Data []byte
	Pos  int   // Bit offset of the next read.
	End  int   // Bit offset where readable data stops.
	Err  error // Sticky; nil until a read fails.
}

// New returns a Reader over all of data.
func New(data []byte) Reader {
	return Reader{Data: data, End: 8 * len(data)}
}

// Reset starts reading data from its first bit and clears Err.
func (r *Reader) Reset(data []byte) {
	*r = Reader{Data: data, End: 8 * len(data)}
}

// Remaining returns the number of readable bits.
func (r *Reader) Remaining() int { return r.End - r.Pos }

// Read reads n bits, 0 <= n <= 32, as an unsigned number.
func (r *Reader) Read(n int) uint32 {
	if r.Err != nil {
		return 0
	}
	if uint(n) > 32 || n > r.End-r.Pos {
		r.Err = io.ErrUnexpectedEOF
		return 0
	}
	return uint32(r.take(n))
}

// Int reads n bits, 0 <= n <= 32, as a nonnegative int.
func (r *Reader) Int(n int) int { return int(r.Read(n)) }

// Read64 reads n bits, 0 <= n <= 64, as an unsigned number.
func (r *Reader) Read64(n int) uint64 {
	if r.Err != nil {
		return 0
	}
	if uint(n) > 64 || n > r.End-r.Pos {
		r.Err = io.ErrUnexpectedEOF
		return 0
	}
	if n > 32 {
		hi := r.take(n - 32)
		return hi<<32 | r.take(32)
	}
	return r.take(n)
}

// Flag reads one bit.
func (r *Reader) Flag() bool { return r.Read(1) != 0 }

// Signed reads n bits, 0 <= n <= 32, as a two's complement number.
func (r *Reader) Signed(n int) int {
	v := r.Read(n)
	if n <= 0 || n > 32 {
		return 0
	}
	return int(int32(v<<(32-n)) >> (32 - n))
}

// Peek returns the next n bits, 0 <= n <= 32, without consuming them. It
// reports false, and does not touch Err, when fewer than n bits remain or
// when Err is set.
func (r *Reader) Peek(n int) (uint32, bool) {
	if r.Err != nil || uint(n) > 32 || n > r.End-r.Pos {
		return 0, false
	}
	return uint32(r.peek(r.Pos, n)), true
}

// Skip consumes n bits.
func (r *Reader) Skip(n int) {
	if r.Err != nil {
		return
	}
	if n < 0 || n > r.End-r.Pos {
		r.Err = io.ErrUnexpectedEOF
		return
	}
	r.Pos += n
}

// Align skips to the next byte boundary.
func (r *Reader) Align() { r.Skip(-r.Pos & 7) }

// Sub consumes the next n bits and returns a Reader limited to them. It
// returns false, and does not touch r, when fewer than n bits remain.
func (r *Reader) Sub(n int) (Reader, bool) {
	if r.Err != nil || n < 0 || n > r.End-r.Pos {
		return Reader{}, false
	}
	sub := Reader{Data: r.Data, Pos: r.Pos, End: r.Pos + n}
	r.Pos += n
	return sub, true
}

// peek returns the n bits, 0 <= n <= 32, at pos. The caller has checked that
// they are readable.
func (r *Reader) peek(pos, n int) uint64 {
	i := pos >> 3
	var w uint64
	if i+8 <= len(r.Data) {
		w = binary.BigEndian.Uint64(r.Data[i:])
	} else {
		for k, b := range r.Data[i:] {
			w |= uint64(b) << (56 - 8*k)
		}
	}
	return w << (pos & 7) >> (64 - n)
}

// take consumes n bits, 0 <= n <= 32, that the caller has checked.
func (r *Reader) take(n int) uint64 {
	v := r.peek(r.Pos, n)
	r.Pos += n
	return v
}
