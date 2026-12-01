package tagdata

import (
	"bufio"
	"io"
)

// PeekReaderAt exposes a bounded view of a buffered stream without consuming it.
// The caller must keep the requested offsets within the reader's buffer.
type PeekReaderAt struct{ *bufio.Reader }

func (r PeekReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if offset < 0 || offset > int64(r.Size()-len(p)) {
		return 0, bufio.ErrBufferFull
	}
	data, err := r.Peek(int(offset) + len(p))
	if int64(len(data)) <= offset {
		return 0, err
	}
	n := copy(p, data[offset:])
	if n < len(p) && err == nil {
		err = io.EOF
	}
	return n, err
}
