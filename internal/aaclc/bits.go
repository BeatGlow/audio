package aaclc

import "io"

type bitReader struct {
	data []byte
	pos  int
	err  error
}

func (b *bitReader) read(n int) int {
	if b.err != nil {
		return 0
	}
	if b.pos+n > len(b.data)*8 {
		b.err = io.ErrUnexpectedEOF
		return 0
	}
	var value int
	for n > 0 {
		available := 8 - b.pos%8
		width := min(n, available)
		part := int(b.data[b.pos/8]) >> (available - width)
		value = value<<width | part&((1<<width)-1)
		b.pos += width
		n -= width
	}
	return value
}

// peekByte borrows the next eight bits without changing the reader state.
func (b *bitReader) peekByte() (byte, bool) {
	index, shift := b.pos/8, b.pos%8
	if b.err != nil || index >= len(b.data) {
		return 0, false
	}
	head := b.data[index] << shift
	if shift == 0 {
		return head, true
	}
	if index+1 >= len(b.data) {
		return 0, false
	}
	return head | b.data[index+1]>>(8-shift), true
}

func (b *bitReader) skip(n int) {
	if b.err != nil {
		return
	}
	if b.pos+n > len(b.data)*8 {
		b.err = io.ErrUnexpectedEOF
		return
	}
	b.pos += n
}

func (b *bitReader) align() { b.skip((-b.pos) & 7) }
