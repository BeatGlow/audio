package flac

import (
	"bytes"
	"errors"
	"io"

	"github.com/BeatGlow/audio/internal/crc"
	core "github.com/BeatGlow/audio/internal/flac"
)

const (
	// frameLimit bounds one frame, as the legacy decoder's read limit does.
	frameLimit = 8 << 20
	// maxFrameHeader is the longest frame header.
	maxFrameHeader = 16
	// initialBuffer is the first size of the read buffer.
	initialBuffer = 64 << 10
	// minRead is the free space that triggers a larger buffer.
	minRead = 16 << 10
)

var errFrameLimit = errors.New("FLAC frame exceeds the size limit")

// splitter cuts a byte stream into frames. A frame has no length field, so
// the splitter looks for the next sync code with a valid header and accepts
// it when the CRC-16 of the bytes before it is zero. The CRC-16 of RFC 9639
// has no initial value and no final inversion, so a frame followed by its
// own checksum leaves a zero remainder.
//
// A frame that does not check out, such as a damaged or cut-off one, ends at
// the first later position that has a valid header, or at the end of input.
// The decoder then reports the damage.
type splitter struct {
	read func(p []byte) (int, error)
	info core.StreamHeader
	hp   *core.HeaderParser

	buf        []byte
	start, end int   // The unread bytes are buf[start:end].
	eof        bool  // The source has no more bytes.
	err        error // A read error other than io.EOF.
	idle       int   // Consecutive reads that returned nothing.

	offset int64 // Input offset of buf[start].
	pts    int64 // Sample number of the frame at buf[start].

	// Trial decoding finds the end of a frame whose checksum chain broke.
	trial *core.Reader
	frame core.Frame
}

// frame is one frame cut by next. Data is valid until the next call.
type frame struct {
	data   []byte
	info   core.FrameInfo
	pts    int64
	offset int64
	// checked reports that the frame's CRC-16 checks out, so a decoder
	// need not compute it again.
	checked bool
}

func newSplitter(read func([]byte) (int, error), info core.StreamHeader) *splitter {
	return &splitter{read: read, info: info, hp: core.NewHeaderParser(), buf: make([]byte, initialBuffer)}
}

// reset drops the buffered bytes and continues at another input position.
func (s *splitter) reset(read func([]byte) (int, error), offset, pts int64) {
	s.read = read
	s.start, s.end = 0, 0
	s.eof, s.err, s.idle = false, nil, 0
	s.offset, s.pts = offset, pts
}

// fill reads more input, growing the buffer when little room is left. It
// reports whether it added bytes.
func (s *splitter) fill() bool {
	if s.eof || s.err != nil {
		return false
	}
	if len(s.buf)-s.end < minRead {
		grown := make([]byte, max(2*len(s.buf), s.end+minRead))
		copy(grown, s.buf[:s.end])
		s.buf = grown
	}
	n, err := s.read(s.buf[s.end:])
	s.end += n
	switch {
	case err == io.EOF:
		s.eof = true
	case err != nil:
		s.err = err
	case n == 0:
		s.idle++
		if s.idle >= 100 {
			s.err = io.ErrNoProgress
		}
	}
	if n > 0 {
		s.idle = 0
	}
	return n > 0
}

// compact moves the unread bytes to the front once the previous frame is
// consumed and the buffer is half spent.
func (s *splitter) compact() {
	switch {
	case s.start == s.end:
		s.start, s.end = 0, 0
	case s.start > len(s.buf)/2:
		s.end = copy(s.buf, s.buf[s.start:s.end])
		s.start = 0
	}
}

// decodedSize decodes the frame at the start of the buffer and returns its
// size. It serves when no later frame header confirms the frame, which is the
// case for the last frame when bytes follow it, such as a tag, and for a frame
// whose successor is damaged. A frame that decodes with both checksums valid
// ends where its decoding does. It also checks a frame that ends in a zero
// byte, which padding after the frame would extend.
func (s *splitter) decodedSize() (int, bool) {
	if s.trial == nil {
		s.trial = core.NewReaderSize(nil, 16)
	}
	data := s.buf[s.start:s.end]
	s.trial.ResetBytes(data)
	if core.Decode(s.trial, s.info.StreamInfo, &s.frame) != nil {
		return 0, false
	}
	return len(data) - s.trial.BufferedInput(), true
}

// next returns the next frame, io.EOF after the last one, or an error. The
// error is io.ErrUnexpectedEOF for a cut-off header and core.ErrUnsupported
// for bytes that start no frame.
func (s *splitter) next() (frame, error) {
	s.compact()
	for s.end-s.start < maxFrameHeader && s.fill() {
	}
	if s.start == s.end {
		if s.err != nil {
			return frame{}, s.err
		}
		return frame{}, io.EOF
	}
	fi, err := s.hp.Parse(s.buf[s.start:s.end], s.info.StreamInfo)
	if err != nil {
		if s.err != nil && errors.Is(err, io.ErrUnexpectedEOF) {
			return frame{}, s.err
		}
		return frame{}, err
	}

	var sum uint16 // CRC-16 of buf[start:sumTo].
	checked := false
	sumTo, first, boundary := s.start, -1, -1
	for i := s.start + 1; boundary < 0; {
		j := bytes.IndexByte(s.buf[i:s.end], 0xff)
		if j < 0 {
			i = s.end
			if i-s.start > frameLimit || !s.fill() {
				break
			}
			continue
		}
		q := i + j
		if s.end-q < maxFrameHeader && s.fill() {
			// Look at this position again with more bytes behind it.
			i = q
			continue
		}
		i = q + 1
		if s.end-q < 2 || s.buf[q+1]&0xfe != 0xf8 {
			continue
		}
		if _, err := s.hp.Parse(s.buf[q:s.end], s.info.StreamInfo); err != nil {
			continue
		}
		if first < 0 {
			first = q
		}
		sum = crc.Update16(sum, s.buf[sumTo:q])
		sumTo = q
		if sum == 0 {
			boundary, checked = q, true
		} else if q-s.start > frameLimit {
			break
		}
	}
	if boundary < 0 {
		if s.err != nil {
			return frame{}, s.err
		}
		if s.eof && crc.Update16(sum, s.buf[sumTo:s.end]) == 0 {
			boundary, checked = s.end, true
		} else if n, ok := s.decodedSize(); ok {
			boundary, checked = s.start+n, true
		} else if first >= 0 {
			boundary = first
		} else if s.end-s.start > frameLimit {
			return frame{}, errFrameLimit
		} else {
			boundary = s.end
		}
	}
	if s.buf[boundary-1] == 0 {
		// Zero bytes leave the CRC-16 at zero, so a frame followed by
		// padding passes. Only the decoder knows where the frame ends.
		if n, ok := s.decodedSize(); ok && n < boundary-s.start {
			boundary, checked = s.start+n, true
		}
	}
	f := frame{data: s.buf[s.start:boundary], info: fi, pts: s.pts, offset: s.offset, checked: checked}
	s.offset += int64(boundary - s.start)
	s.pts += int64(fi.BlockSize)
	s.start = boundary
	return f, nil
}
