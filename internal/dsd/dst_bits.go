package dsd

import "github.com/BeatGlow/audio/internal/bits"

// dstBitReader reads DST syntax elements. Its reads return errInvalidDST
// instead of latching the underlying reader's error.
type dstBitReader struct {
	bits.Reader
}

func (r *dstBitReader) read(width int) (int, error) {
	value := r.Read(width)
	if r.Err != nil {
		return 0, errInvalidDST
	}
	return int(value), nil
}

func newDSTBitReader(data []byte) dstBitReader {
	return dstBitReader{Reader: bits.New(data)}
}
