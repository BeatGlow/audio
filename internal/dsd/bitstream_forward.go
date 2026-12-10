package dsd

import (
	"io"

	"github.com/BeatGlow/audio/media"
)

// ForwardReaderAt lets the header parsers read a forward-only input. It
// serves reads at or after the end of the previous read by skipping the gap,
// and fails with media.ErrSeekRequired for an earlier offset.
type ForwardReaderAt struct {
	r      io.Reader
	offset int64
}

// NewForwardReaderAt wraps r, positioned at offset in the file.
func NewForwardReaderAt(r io.Reader, offset int64) *ForwardReaderAt {
	return &ForwardReaderAt{r: r, offset: offset}
}

// ReadAt implements io.ReaderAt for non-decreasing offsets.
func (f *ForwardReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	if offset < f.offset {
		return 0, media.ErrSeekRequired
	}
	if offset > f.offset {
		skipped, err := io.CopyN(io.Discard, f.r, offset-f.offset)
		f.offset += skipped
		if err != nil {
			return 0, err
		}
	}
	n, err := io.ReadFull(f.r, p)
	f.offset = offset + int64(n)
	return n, err
}
