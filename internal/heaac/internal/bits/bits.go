// Adapted for BeatGlow from CloudBurrow. See UPSTREAM.md.

// Package bits implements the MSB-first bit I/O used by AAC syntax elements.
package bits

import (
	"errors"
	"io"
)

// ErrInvalidBitCount reports a request that cannot fit in a uint64.
var ErrInvalidBitCount = errors.New("bit count must be between 0 and 64")

// BitReader reads fields most-significant bit first.
type BitReader struct {
	buf  []byte
	bits int
	end  int
}

// NewBitReader returns an MSB-first reader over data.
func NewBitReader(data []byte) *BitReader {
	return &BitReader{
		buf: data,
		end: 8 * len(data),
	}
}

// NewReader is a short form of NewBitReader.
func NewReader(data []byte) *BitReader {
	return NewBitReader(data)
}

// ReadBits returns the next n bits as an unsigned integer.
func (r *BitReader) ReadBits(n int) (uint64, error) {
	if n < 0 || n > 64 {
		return 0, ErrInvalidBitCount
	}
	if n > r.Remaining() {
		return 0, io.ErrUnexpectedEOF
	}

	var value uint64
	for range n {
		value = value<<1 | uint64((r.buf[r.bits/8]>>(7-r.bits%8))&1)
		r.bits++
	}
	return value, nil
}

// ReadBit returns the next bit.
func (r *BitReader) ReadBit() (bool, error) {
	value, err := r.ReadBits(1)
	return value != 0, err
}

// Position returns the number of consumed bits.
func (r *BitReader) Position() int {
	return r.bits
}

// Remaining returns the number of unread bits.
func (r *BitReader) Remaining() int {
	return r.end - r.bits
}

// Take advances the reader and returns a reader bounded to the next n bits.
func (r *BitReader) Take(n int) (*BitReader, error) {
	if n < 0 || n > r.Remaining() {
		return nil, io.ErrUnexpectedEOF
	}
	window := &BitReader{
		buf:  r.buf,
		bits: r.bits,
		end:  r.bits + n,
	}
	r.bits += n
	return window, nil
}
