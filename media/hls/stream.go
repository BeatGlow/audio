package hls

import (
	"context"
	"io"
)

// Stream reads the segments of one run, the stretch between discontinuities,
// as one byte stream for media.NewReader. Get one from [Reader.Stream].
type Stream struct {
	r     *Reader
	ctx   context.Context
	cur   *Segment
	last  *Segment // the segment the latest data came from, without Body
	held  *Segment // the segment that starts the next run
	pre   []byte   // bytes read ahead of cur, to deliver first
	strip bool     // drop the ID3 tags at the start of cur
	any   bool     // a segment was delivered before
	done  bool     // ENDLIST reached
	err   error
}

// Stream returns a [Stream] over the segments. It closes each body once read.
// ctx governs the fetches and waits. Use one Stream at a time and not
// together with Next.
//
// A packed audio segment starts with an ID3 tag that carries the timestamp
// (RFC 8216 section 3.4). The Stream passes that tag on at the start of the
// first segment and of each run after a discontinuity, where a media reader
// starts and may read the metadata, and drops the tags at the start of every
// other segment, so the audio reads as one continuous stream.
func (r *Reader) Stream(ctx context.Context) *Stream {
	return &Stream{r: r, ctx: ctx}
}

// Read reads the current run. It returns io.EOF at the end of the run, before
// a segment that follows a discontinuity (a segment tagged EXT-X-DISCONTINUITY
// or one that follows skipped segments), and after EXT-X-ENDLIST. The first
// segment never starts a new run. An error other than io.EOF ends the Stream
// and Err reports it.
func (s *Stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if s.err != nil {
		return 0, s.err
	}
	for {
		if len(s.pre) > 0 {
			n := copy(p, s.pre)
			s.pre = s.pre[n:]
			return n, nil
		}
		if s.cur != nil {
			n, err := s.cur.Body.Read(p)
			if err == io.EOF {
				_ = s.cur.Body.Close()
				s.cur = nil
				err = nil
			}
			if err != nil {
				s.err = err
			}
			if n > 0 || err != nil {
				return n, err
			}
			continue
		}
		if s.held != nil || s.done {
			return 0, io.EOF
		}
		seg, err := s.r.Next(s.ctx)
		if err == io.EOF {
			s.done = true
			return 0, io.EOF
		}
		if err != nil {
			s.err = err
			return 0, err
		}
		if seg.Discontinuity && s.any {
			s.held = seg
			return 0, io.EOF
		}
		s.cur = seg
		s.setLast(seg)
		s.strip, s.any = s.any, true
		if s.strip {
			if err := s.skipID3(); err != nil {
				s.err = err
				return 0, err
			}
		}
	}
}

// NextRun moves past a discontinuity so that Read continues with the next
// run. If the current run is not read to its end, NextRun skips the rest of
// it. It returns false when the playlist has ended or after an error, which
// Err reports.
func (s *Stream) NextRun() bool {
	if s.err != nil {
		return false
	}
	for s.held == nil && !s.done && s.err == nil {
		var buf [4096]byte
		if _, err := s.Read(buf[:]); err != nil && err != io.EOF {
			return false
		}
	}
	if s.held == nil {
		return false
	}
	s.cur, s.held = s.held, nil
	s.setLast(s.cur)
	s.strip = false
	return true
}

// Segment returns the segment that the latest Read returned data from, with
// its URI, Sequence, Duration, Discontinuity flag and Title (the EXTINF
// title, which radio stations often use for the current track), and a nil
// Body. It returns nil before the first segment. After NextRun it describes
// the first segment of the new run.
func (s *Stream) Segment() *Segment {
	if s.last == nil {
		return nil
	}
	seg := *s.last
	return &seg
}

func (s *Stream) setLast(seg *Segment) {
	last := *seg
	last.Body = nil
	s.last = &last
}

// Err returns the error that ended the Stream, or nil.
func (s *Stream) Err() error { return s.err }

// skipID3 drops the ID3v2 tags at the start of the current segment. Bytes
// that turn out not to be a tag are kept in s.pre.
func (s *Stream) skipID3() error {
	body := s.cur.Body
	for {
		var h [10]byte
		n, err := io.ReadFull(body, h[:])
		size, ok := id3Size(h[:n])
		if !ok {
			s.pre = append(s.pre, h[:n]...)
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				err = nil
			}
			return err
		}
		if _, err := io.CopyN(io.Discard, body, size); err != nil {
			if err == io.EOF {
				// The tag runs past the end of the segment.
				return nil
			}
			return err
		}
	}
}

// id3Size returns the number of bytes after the 10-byte header of an ID3v2
// tag, or false if b does not start with a tag header (id3.org, ID3v2.4.0
// main structure, section 3.1).
func id3Size(b []byte) (int64, bool) {
	if len(b) < 10 || b[0] != 'I' || b[1] != 'D' || b[2] != '3' || b[3] == 0xFF || b[4] == 0xFF {
		return 0, false
	}
	var n int64
	for _, c := range b[6:10] {
		if c&0x80 != 0 {
			return 0, false
		}
		n = n<<7 | int64(c)
	}
	if b[5]&0x10 != 0 {
		n += 10 // footer
	}
	return n, true
}
