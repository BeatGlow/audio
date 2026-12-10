package dts

import "io"

// source is a window over a forward-only reader. peek returns bytes without
// consuming them, so a reader can look at an access unit's header before it
// knows the unit's length, and bytes it returned stay valid until the next
// peek or skip.
type source struct {
	r     io.Reader
	buf   []byte // The whole slice is the window's storage.
	start int    // The first unconsumed byte.
	end   int    // The end of the bytes read.
	base  int64  // Offset of buf[0] from the start of the input.
	limit int64  // Offset where the stream ends, or -1.
	err   error  // A sticky read error, io.EOF at the end.
}

func newSource(r io.Reader, off, limit int64) *source {
	return &source{r: r, buf: make([]byte, 64<<10), base: off, limit: limit}
}

// pos is the offset of the next unconsumed byte.
func (s *source) pos() int64 { return s.base + int64(s.start) }

// peek returns up to n bytes. It returns fewer only at the end of the input
// or its limit, or after a read error, which it then returns.
func (s *source) peek(n int) ([]byte, error) {
	if s.end-s.start < n && s.start > 0 {
		s.end = copy(s.buf, s.buf[s.start:s.end])
		s.base += int64(s.start)
		s.start = 0
	}
	if n > len(s.buf) {
		grown := make([]byte, max(2*len(s.buf), n))
		copy(grown, s.buf[:s.end])
		s.buf = grown
	}
	for s.end-s.start < n && s.err == nil {
		room := s.buf[s.end:]
		if s.limit >= 0 {
			left := s.limit - (s.base + int64(s.end))
			if left <= 0 {
				s.err = io.EOF
				break
			}
			if int64(len(room)) > left {
				room = room[:left]
			}
		}
		m, err := s.r.Read(room)
		s.end += m
		if err != nil {
			s.err = err
		}
	}
	avail := s.buf[s.start:s.end]
	if len(avail) >= n {
		return avail[:n:n], nil
	}
	if s.err == io.EOF {
		return avail, nil
	}
	return avail, s.err
}

// skip consumes n bytes, reading through those not yet buffered. It returns
// io.ErrUnexpectedEOF when the input ends first.
func (s *source) skip(n int64) error {
	for n > 0 {
		if s.start == s.end {
			s.base += int64(s.start)
			s.start, s.end = 0, 0
			b, err := s.peek(1)
			if len(b) == 0 {
				if err == nil || err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return err
			}
		}
		step := min(n, int64(s.end-s.start))
		s.start += int(step)
		n -= step
	}
	return nil
}

// truncate drops buffered bytes at and after the offset and ends the
// input there.
func (s *source) truncate(at int64) {
	s.limit = at
	if bufEnd := s.base + int64(s.end); bufEnd > at {
		s.end = int(max(at-s.base, int64(s.start)))
	}
	if s.base+int64(s.end) >= at {
		s.err = io.EOF
	}
}
