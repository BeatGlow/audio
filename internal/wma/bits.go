package wma

import (
	"io"

	"github.com/BeatGlow/audio/internal/bits"
)

// bitReader reads the packet fields, which WMA packs most significant bit
// first.
type bitReader = bits.Reader

func packetBits(data []byte) bitReader { return bits.New(data) }

type carryBits struct {
	data  []byte
	size  int
	limit int
}

func (c *carryBits) append(r *bitReader, count int) error {
	const maxCarryBits = 32 << 10 << 3
	if count > r.End-r.Pos {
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
		c.data[c.size/8] |= byte(r.Int(take) << (free - take))
		c.size += take
		count -= take
	}
	return r.Err
}

func (c *carryBits) clear() {
	c.data, c.size = c.data[:0], 0
}
