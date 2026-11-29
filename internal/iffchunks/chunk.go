// Package iffchunks reads bounded chunk headers in IFF-based audio containers.
package iffchunks

import (
	"encoding/binary"
	"io"
)

const (
	FileHeaderSize = 12
	HeaderSize     = 8
	MaxChunks      = 4096
	MaxTextBytes   = 1 << 20
	MaxTagBytes    = 16 << 20
)

// ReadHeader reads the chunk identity and its 32-bit payload length.
func ReadHeader(source io.ReaderAt, pos, end int64, order binary.ByteOrder) (id string, size int64, err error) {
	var raw [HeaderSize]byte
	if pos < 0 || pos > end-HeaderSize {
		return "", 0, io.ErrUnexpectedEOF
	}
	if _, err := source.ReadAt(raw[:], pos); err != nil {
		return "", 0, err
	}
	return string(raw[:4]), int64(order.Uint32(raw[4:])), nil
}

// End returns the next chunk offset including word alignment.
func End(start, size, limit int64) (int64, error) {
	if size < 0 || start > limit || size > limit-start {
		return 0, io.ErrUnexpectedEOF
	}
	end := start + size
	if size%2 != 0 && end < limit {
		end++
	}
	return end, nil
}

// Reserve reduces the metadata budget before a payload is read.
func Reserve(budget *int64, size int64) error {
	if size < 0 || size > *budget {
		return io.ErrShortBuffer
	}
	*budget -= size
	return nil
}
