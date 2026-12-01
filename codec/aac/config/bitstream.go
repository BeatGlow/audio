package config

import "io"

// BitWindow is a bounded view of AAC extension bits.
type BitWindow struct {
	data     []byte
	pos, end int
}

// NewBitWindow reads the full payload, most significant bit first.
func NewBitWindow(data []byte) *BitWindow {
	return &BitWindow{data: data, end: 8 * len(data)}
}

func (r *BitWindow) Position() int { return r.pos }

func (r *BitWindow) Remaining() int { return r.end - r.pos }

func (r *BitWindow) ReadBits(n int) (uint64, error) {
	if n < 0 || n > 64 || n > r.Remaining() {
		return 0, io.ErrUnexpectedEOF
	}
	var value uint64
	for n > 0 {
		width := min(n, 8-r.pos%8)
		shift := 8 - r.pos%8 - width
		part := r.data[r.pos/8] >> shift & byte((1<<width)-1)
		value = value<<width | uint64(part)
		r.pos += width
		n -= width
	}
	return value, nil
}

func (r *BitWindow) Take(n int) (*BitWindow, error) {
	if n < 0 || n > r.Remaining() {
		return nil, io.ErrUnexpectedEOF
	}
	part := &BitWindow{data: r.data, pos: r.pos, end: r.pos + n}
	r.pos += n
	return part, nil
}

// Bits latches errors while reading the extension syntax.
type Bits struct {
	Reader *BitWindow
	Err    error
}

func (b *Bits) Uint(n int) int {
	if b.Err != nil {
		return 0
	}
	v, err := b.Reader.ReadBits(n)
	b.Err = err
	return int(v)
}

func (b *Bits) Skip(n int) {
	if b.Err == nil {
		_, b.Err = b.Reader.Take(n)
	}
}

func (b *Bits) Position() int { return b.Reader.Position() }
