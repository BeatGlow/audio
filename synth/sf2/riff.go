package sf2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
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
	return fmt.Errorf("sf2: reading %s: %w", what, err)
}

// scope walks the chunks inside a RIFF container. left is the number of
// bytes still inside the enclosing LIST, or -1 for the unbounded top level.
type scope struct {
	r    io.Reader
	left int64
}

// next reads a chunk header. It reports ok false at the end of the scope.
// A caller must consume the body with body or skip before calling next
// again.
func (s *scope) next() (id string, size uint32, ok bool, err error) {
	if s.left >= 0 && s.left < 8 {
		// Leniency: fewer than eight bytes cannot hold a chunk. Drop the
		// remainder, which real files have as stray padding.
		if s.left > 0 {
			if _, err := io.CopyN(io.Discard, s.r, s.left); err != nil {
				return "", 0, false, ioErr(err, "list padding")
			}
			s.left = 0
		}
		return "", 0, false, nil
	}
	var h [8]byte
	n, err := io.ReadFull(s.r, h[:])
	if err != nil {
		if s.left < 0 && n == 0 && errors.Is(err, io.EOF) {
			return "", 0, false, nil // clean end of the file
		}
		return "", 0, false, ioErr(err, "chunk header")
	}
	id = string(h[:4])
	size = binary.LittleEndian.Uint32(h[4:])
	if s.left >= 0 {
		s.left -= 8
		if int64(size) > s.left {
			return "", 0, false, errf("chunk %q size %d exceeds its list (%d bytes left)", id, size, s.left)
		}
	}
	return id, size, true, nil
}

// finish accounts for a chunk body of the given size that was consumed, and
// reads the pad byte of an odd-sized chunk.
func (s *scope) finish(size uint32) error {
	if s.left >= 0 {
		s.left -= int64(size)
	}
	if size&1 == 0 {
		return nil
	}
	if s.left == 0 {
		return nil // leniency: the pad byte of a final chunk may be missing.
	}
	var p [1]byte
	if _, err := io.ReadFull(s.r, p[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return nil // leniency: end of file instead of the pad byte.
		}
		return ioErr(err, "pad byte")
	}
	if s.left > 0 {
		s.left--
	}
	return nil
}

// body reads a chunk body. The buffer grows only as data arrives, so a
// bogus size cannot allocate more than the file holds.
func (s *scope) body(id string, size uint32) ([]byte, error) {
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(s.r, int64(size)))
	if err != nil {
		return nil, ioErr(err, "chunk "+id)
	}
	if n < int64(size) {
		return nil, errf("truncated chunk %q: %d of %d bytes", id, n, size)
	}
	if err := s.finish(size); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// skip discards a chunk body.
func (s *scope) skip(id string, size uint32) error {
	n, err := io.CopyN(io.Discard, s.r, int64(size))
	if err != nil {
		if errors.Is(err, io.EOF) {
			return errf("truncated chunk %q: %d of %d bytes", id, n, size)
		}
		return ioErr(err, "chunk "+id)
	}
	return s.finish(size)
}

// enterList reads the list type of a LIST chunk and returns a scope over its
// sub-chunks.
func (s *scope) enterList(size uint32) (string, *scope, error) {
	if size < 4 {
		return "", nil, errf("LIST chunk of %d bytes has no type", size)
	}
	var t [4]byte
	if _, err := io.ReadFull(s.r, t[:]); err != nil {
		return "", nil, ioErr(err, "list type")
	}
	return string(t[:]), &scope{r: s.r, left: int64(size) - 4}, nil
}

// leave accounts for a fully walked inner list in its parent.
func (s *scope) leave(size uint32) error { return s.finish(size) }

// skipList discards the rest of a LIST chunk whose type was already read.
func (s *scope) skipList(size uint32) error {
	if n, err := io.CopyN(io.Discard, s.r, int64(size)-4); err != nil {
		if errors.Is(err, io.EOF) {
			return errf("truncated LIST chunk: %d of %d bytes", n+4, size)
		}
		return ioErr(err, "LIST chunk")
	}
	return s.finish(size)
}
