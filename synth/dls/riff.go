package dls

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// errf returns an error that wraps ErrFormat.
func errf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrFormat}, args...)...)
}

// ioErr maps a short read to ErrFormat and passes other I/O errors through.
func ioErr(err error, what string) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errf("truncated %s", what)
	}
	return fmt.Errorf("dls: reading %s: %w", what, err)
}

func le16(b []byte) uint16 { return binary.LittleEndian.Uint16(b) }
func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// zstr decodes a zero terminated string field.
func zstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return strings.TrimRight(string(b), " ")
}

// top walks the chunks at the top level of the file, which has no known
// end: the RIFF size is ignored.
type top struct{ r io.Reader }

// next reads a chunk header. It reports ok false at a clean end of file.
func (t *top) next() (id string, size uint32, ok bool, err error) {
	var h [8]byte
	_, err = io.ReadFull(t.r, h[:])
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			// A clean end of the file, or fewer than eight stray bytes.
			return "", 0, false, nil
		}
		return "", 0, false, ioErr(err, "chunk header")
	}
	return string(h[:4]), le32(h[4:]), true, nil
}

// finish reads the pad byte of an odd-sized chunk. A missing pad byte at the
// end of the file is accepted.
func (t *top) finish(size uint32) error {
	if size&1 == 0 {
		return nil
	}
	var p [1]byte
	if _, err := io.ReadFull(t.r, p[:]); err != nil && !errors.Is(err, io.EOF) {
		return ioErr(err, "pad byte")
	}
	return nil
}

// body reads a chunk body. The buffer grows only as data arrives, so a
// bogus size cannot allocate more than the file holds.
func (t *top) body(id string, size uint32) ([]byte, error) {
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(t.r, int64(size)))
	if err != nil {
		return nil, ioErr(err, "chunk "+id)
	}
	if n < int64(size) {
		return nil, errf("truncated chunk %q: %d of %d bytes", id, n, size)
	}
	return buf.Bytes(), t.finish(size)
}

// skip discards a chunk body.
func (t *top) skip(id string, size uint32) error {
	n, err := io.CopyN(io.Discard, t.r, int64(size))
	if err != nil {
		if errors.Is(err, io.EOF) {
			return errf("truncated chunk %q: %d of %d bytes", id, n, size)
		}
		return ioErr(err, "chunk "+id)
	}
	return t.finish(size)
}

// chunk is a chunk of an in-memory list.
type chunk struct {
	id   string
	data []byte
}

// list returns the type and the sub-chunks of a LIST chunk, and false for
// any other chunk.
func (c chunk) list() (kind string, body []byte, ok bool) {
	if c.id != "LIST" || len(c.data) < 4 {
		return "", nil, false
	}
	return string(c.data[:4]), c.data[4:], true
}

// walk splits the body of a list into chunks. A chunk that exceeds the list
// is an error. Leniency: the pad byte of the final chunk may be missing and
// fewer than eight stray bytes at the end are dropped.
func walk(b []byte) ([]chunk, error) {
	var out []chunk
	for len(b) >= 8 {
		size := uint64(le32(b[4:]))
		if size > uint64(len(b)-8) {
			return nil, errf("chunk %q of %d bytes exceeds its list (%d bytes left)", b[:4], size, len(b)-8)
		}
		out = append(out, chunk{id: string(b[:4]), data: b[8 : 8+size]})
		next := 8 + size + size&1
		if next > uint64(len(b)) {
			next = uint64(len(b))
		}
		b = b[next:]
	}
	return out, nil
}
