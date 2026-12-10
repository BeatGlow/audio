package aaclc

import "github.com/BeatGlow/audio/internal/bits"

type bitReader = bits.Reader

// peekByte borrows the next eight bits without changing the reader state.
func peekByte(b *bitReader) (byte, bool) {
	v, ok := b.Peek(8)
	return byte(v), ok
}
