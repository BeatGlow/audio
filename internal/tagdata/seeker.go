package tagdata

import (
	"errors"
	"io"
	"sync"
)

// ReaderAt uses random reads when available and otherwise serializes seeks
// and restores the original position after each read.
func ReaderAt(source io.ReadSeeker) io.ReaderAt {
	if reader, ok := source.(io.ReaderAt); ok {
		return reader
	}
	return &seekReaderAt{source: source}
}

type seekReaderAt struct {
	mu     sync.Mutex
	source io.ReadSeeker
}

func (r *seekReaderAt) ReadAt(dst []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	position, err := r.source.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	if _, err := r.source.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.ReadFull(r.source, dst)
	_, seekErr := r.source.Seek(position, io.SeekStart)
	return n, errors.Join(err, seekErr)
}
