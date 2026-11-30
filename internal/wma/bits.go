package wma

import "io"

// WMA packs the most significant bit first.
type bitReader struct {
	data []byte
	pos  int
	end  int
	err  error
}

func packetBits(data []byte) bitReader {
	return bitReader{data: data, end: 8 * len(data)}
}

func (r *bitReader) read(width int) int {
	if r.err != nil {
		return 0
	}
	if width > r.end-r.pos {
		r.err = io.ErrUnexpectedEOF
		return 0
	}
	var value int
	for width > 0 {
		free := 8 - r.pos%8
		take := min(width, free)
		chunk := int(r.data[r.pos/8] >> (free - take))
		value = value<<take | chunk&(1<<take-1)
		r.pos += take
		width -= take
	}
	return value
}

func (r *bitReader) skip(width int) {
	if r.err != nil {
		return
	}
	if width > r.end-r.pos {
		r.err = io.ErrUnexpectedEOF
		return
	}
	r.pos += width
}

func (r *bitReader) align() {
	r.read(-r.pos & 7)
}

type carryBits struct {
	data  []byte
	size  int
	limit int
}

func (c *carryBits) append(r *bitReader, count int) error {
	const maxCarryBits = 32 << 10 << 3
	if count > r.end-r.pos {
		return io.ErrUnexpectedEOF
	}
	limit := c.limit
	if limit == 0 {
		limit = maxCarryBits
	}
	if count > limit-c.size {
		return malformed("bit reservoir exceeds %d bytes", limit/8)
	}
	for count > 0 {
		if c.size%8 == 0 {
			c.data = append(c.data, 0)
		}
		free := 8 - c.size%8
		take := min(free, count)
		c.data[c.size/8] |= byte(r.read(take) << (free - take))
		c.size += take
		count -= take
	}
	return r.err
}

func (c *carryBits) clear() {
	c.data, c.size = c.data[:0], 0
}
