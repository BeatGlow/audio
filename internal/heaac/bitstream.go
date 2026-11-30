package heaac

import "io"

type extensionBits struct {
	data     []byte
	pos, end int
}

func newExtensionBits(data []byte) *extensionBits {
	return &extensionBits{data: data, end: 8 * len(data)}
}

func (r *extensionBits) Position() int { return r.pos }

func (r *extensionBits) Remaining() int { return r.end - r.pos }

func (r *extensionBits) ReadBits(n int) (uint64, error) {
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

func (r *extensionBits) Take(n int) (*extensionBits, error) {
	if n < 0 || n > r.Remaining() {
		return nil, io.ErrUnexpectedEOF
	}
	part := &extensionBits{data: r.data, pos: r.pos, end: r.pos + n}
	r.pos += n
	return part, nil
}

// bitr latches errors while reading the extension syntax.
type bitr struct {
	r   *extensionBits
	err error
}

func (b *bitr) u(n int) int {
	if b.err != nil {
		return 0
	}
	v, err := b.r.ReadBits(n)
	b.err = err
	return int(v)
}

func (b *bitr) skip(n int) {
	if b.err == nil {
		_, b.err = b.r.Take(n)
	}
}

func (b *bitr) pos() int { return b.r.Position() }
