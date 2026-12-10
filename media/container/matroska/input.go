package matroska

import (
	"bufio"
	"io"

	"github.com/BeatGlow/audio/media"
)

// bufferSize is the read-ahead of the sequential reader.
const bufferSize = 16 << 10

// input reads a file front to back, and with random access also repositions.
// pos is the offset of the next byte it returns.
type input struct {
	br   *bufio.Reader
	pos  int64
	at   io.ReaderAt // Nil when the input is forward-only.
	size int64       // -1 when the input is forward-only.
	sr   io.SectionReader
}

func newInput(in media.Input) *input {
	c := &input{size: -1}
	if in.RandomAccess() {
		c.at, c.size = in.At, in.Size
		c.sr = *io.NewSectionReader(in.At, 0, in.Size)
		c.br = bufio.NewReaderSize(&c.sr, bufferSize)
		return c
	}
	c.br = bufio.NewReaderSize(in.Reader, bufferSize)
	return c
}

// random reports whether the input can be repositioned.
func (c *input) random() bool { return c.at != nil }

// seek repositions a random-access input at offset.
func (c *input) seek(offset int64) {
	offset = min(max(offset, 0), c.size)
	c.sr = *io.NewSectionReader(c.at, offset, c.size-offset)
	c.br.Reset(&c.sr)
	c.pos = offset
}

// peek returns up to n bytes without consuming them. It fails only when no
// byte is left.
func (c *input) peek(n int) ([]byte, error) {
	b, err := c.br.Peek(n)
	if len(b) > 0 {
		return b, nil
	}
	if err == nil {
		err = io.EOF
	}
	return nil, err
}

// discard consumes n bytes, or fails with io.ErrUnexpectedEOF.
func (c *input) discard(n int64) error {
	for n > 0 {
		step := int(min(n, 1<<30))
		d, err := c.br.Discard(step)
		c.pos += int64(d)
		n -= int64(d)
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return err
		}
	}
	return nil
}

// skip consumes n bytes, repositioning instead of reading when the input
// allows it and the bytes are not buffered. Skipping past the end of a
// random-access input is not an error. The next read reports the end.
func (c *input) skip(n int64) error {
	if n <= 0 {
		return nil
	}
	if c.random() && n > int64(c.br.Buffered()) {
		c.seek(c.pos + n)
		return nil
	}
	return c.discard(n)
}

// readFull fills p, or fails with io.ErrUnexpectedEOF.
func (c *input) readFull(p []byte) error {
	n, err := io.ReadFull(c.br, p)
	c.pos += int64(n)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return err
}
