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
