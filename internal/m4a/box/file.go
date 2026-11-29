package box

import (
	"encoding/binary"
	"io"
)

// FileBox describes a box extent within a seekable source.
type FileBox struct {
	Type             FourCC
	Start, Body, End int64
}

// ReadFileBox reads one box header bounded by its parent. It does not read
// the payload. The caller can reuse scratch across headers.
func ReadFileBox(source io.ReaderAt, start, end int64, prefix *[16]byte) (FileBox, error) {
	if start < 0 || start > end-8 {
		return FileBox{}, io.ErrUnexpectedEOF
	}
	if _, err := source.ReadAt(prefix[:8], start); err != nil {
		return FileBox{}, err
	}
	header := prefix[:8]
	if binary.BigEndian.Uint32(header) == 1 {
		if start > end-16 {
			return FileBox{}, io.ErrUnexpectedEOF
		}
		if _, err := source.ReadAt(prefix[8:], start+8); err != nil {
			return FileBox{}, err
		}
		header = prefix[:]
	}
	parsed, err := ParseHeader(header)
	if err != nil {
		return FileBox{}, err
	}
	length := parsed.Total
	if parsed.ToEnd {
		length = end - start
	}
	if length > end-start {
		return FileBox{}, io.ErrUnexpectedEOF
	}
	return FileBox{
		Type:  parsed.Type,
		Start: start,
		Body:  start + parsed.HeaderLen,
		End:   start + length,
	}, nil
}
