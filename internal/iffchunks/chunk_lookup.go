package iffchunks

import (
	"encoding/binary"
	"io"
)

// ReadChunk scans bounded RIFF or FORM headers without reading skipped payloads.
func ReadChunk(file io.ReaderAt, size int64, name string, order binary.ByteOrder, buf []byte) int {
	offset, length := ChunkBounds(file, size, name, order)
	if length == 0 {
		return 0
	}
	n, _ := file.ReadAt(buf[:min(int64(len(buf)), length)], offset)
	return n
}

// ChunkBounds returns the payload offset and length of a bounded IFF chunk.
func ChunkBounds(file io.ReaderAt, size int64, name string, order binary.ByteOrder) (int64, int64) {
	var header [8]byte
	for offset, scanned := int64(12), 0; offset <= size-8 && scanned < 64; scanned++ {
		if _, err := file.ReadAt(header[:], offset); err != nil {
			return 0, 0
		}
		offset += 8
		length := int64(order.Uint32(header[4:]))
		if length > size-offset {
			return 0, 0
		}
		if string(header[:4]) == name {
			return offset, length
		}
		offset += length + length%2
	}
	return 0, 0
}
