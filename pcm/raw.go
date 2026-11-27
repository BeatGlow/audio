// Package pcm adapts PCM sources and sinks without owning their transports.
package pcm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

type rawSource[T audio.Sample] struct {
	reader io.Reader
	format audio.PCMFormat
	order  binary.ByteOrder
	width  int
	little bool
	stride int
	buffer []byte
}

// NewRawSource opens interleaved PCM at the reader's current position. Integer
// samples occupy 8, 16, 24, or 32 bits. The caller owns the reader.
func NewRawSource[T audio.Sample](r io.Reader, format audio.PCMFormat, order binary.ByteOrder) (audio.Source[T], error) {
	return newRawSource[T](r, format, order)
}

func newRawSource[T audio.Sample](r io.Reader, format audio.PCMFormat, order binary.ByteOrder) (*rawSource[T], error) {
	if r == nil || order == nil {
		return nil, errors.New("raw PCM requires a reader and byte order")
	}
	width, stride, err := rawGeometry[T](format)
	if err != nil {
		return nil, err
	}
	return &rawSource[T]{reader: r, format: format.Clone(), order: order, width: width, little: order.Uint16([]byte{1, 0}) == 1, stride: stride}, nil
}

func rawGeometry[T audio.Sample](format audio.PCMFormat) (width, stride int, err error) {
	if err := audio.ValidatePCMFormat[T](format); err != nil {
		return 0, 0, err
	}
	bits := format.Encoding.Bits
	if format.Encoding.Kind != audio.FloatPCM && bits != 8 && bits != 16 && bits != 24 && bits != 32 {
		return 0, 0, fmt.Errorf("%w: unsupported raw PCM bit depth %d", audio.ErrPCMFormat, bits)
	}
	width = bits / 8
	if len(format.Layout) > math.MaxInt/width {
		return 0, 0, fmt.Errorf("%w: raw PCM frame too large", audio.ErrPCMFormat)
	}
	return width, len(format.Layout) * width, nil
}

func (s *rawSource[T]) PCMFormat() audio.PCMFormat { return s.format.Clone() }

func (s *rawSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: raw PCM buffer has wrong channel count", audio.ErrPCMFormat)
	}
	frames := dst.Samples()
	if frames == 0 {
		return 0, nil
	}
	if frames > math.MaxInt/s.stride {
		return 0, io.ErrShortBuffer
	}
	// Bound scratch growth even when a caller requests a long read.
	frames = min(frames, max(1, (32<<10)/s.stride))
	size := frames * s.stride
	if cap(s.buffer) < size {
		s.buffer = make([]byte, size)
	}
	n, err := io.ReadFull(s.reader, s.buffer[:size])
	frames = n / s.stride
	for channel := range dst {
		src := s.buffer[channel*s.width:]
		for i := range dst[channel][:frames] {
			offset := i * s.stride
			dst[channel][i] = s.decode(src[offset : offset+s.width])
		}
	}
	return frames, err
}

func (s *rawSource[T]) decode(sample []byte) T {
	encoding := s.format.Encoding
	if encoding.Kind == audio.FloatPCM {
		if len(sample) == 4 {
			return T(math.Float32frombits(s.order.Uint32(sample)))
		}
		return T(math.Float64frombits(s.order.Uint64(sample)))
	}
	var value uint32
	switch len(sample) {
	case 1:
		value = uint32(sample[0])
	case 2:
		value = uint32(s.order.Uint16(sample))
	case 3:
		if s.little {
			value = uint32(sample[0]) | uint32(sample[1])<<8 | uint32(sample[2])<<16
		} else {
			value = uint32(sample[2]) | uint32(sample[1])<<8 | uint32(sample[0])<<16
		}
	default:
		value = s.order.Uint32(sample)
	}
	if encoding.Kind == audio.SignedPCM {
		shift := 32 - encoding.Bits
		return T(int32(value<<shift) >> shift)
	}
	return T(value)
}

type seekableRawSource[T audio.Sample] struct {
	*rawSource[T]
	seeker io.ReadSeeker
	start  int64
	frames int64
}

// NewRawReadSeeker opens raw PCM with time seeking and a known duration. Time
// zero corresponds to the reader's position when opened.
func NewRawReadSeeker[T audio.Sample](r io.ReadSeeker, format audio.PCMFormat, order binary.ByteOrder) (interface {
	audio.Source[T]
	audio.TimeSeeker
	audio.DurationSource
}, error) {
	source, err := newRawSource[T](r, format, order)
	if err != nil {
		return nil, err
	}
	start, err := r.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	end, endErr := r.Seek(0, io.SeekEnd)
	_, restoreErr := r.Seek(start, io.SeekStart)
	if err := errors.Join(endErr, restoreErr); err != nil {
		return nil, err
	}
	if start < 0 || end < start || (end-start)%int64(source.stride) != 0 {
		return nil, io.ErrUnexpectedEOF
	}
	return &seekableRawSource[T]{rawSource: source, seeker: r, start: start, frames: (end - start) / int64(source.stride)}, nil
}

func (s *seekableRawSource[T]) Duration() (time.Duration, bool) {
	return pcmformat.TimeAtFrame(s.frames, s.format.RateHz)
}

func (s *seekableRawSource[T]) SeekTime(at time.Duration) (time.Duration, error) {
	frame, ok := pcmformat.FrameAt(at, s.format.RateHz)
	if !ok || frame > s.frames {
		return 0, errors.New("raw PCM seek outside source")
	}
	actual, ok := pcmformat.TimeAtFrame(frame, s.format.RateHz)
	if !ok {
		return 0, errors.New("raw PCM seek time overflow")
	}
	_, err := s.seeker.Seek(s.start+frame*int64(s.stride), io.SeekStart)
	return actual, err
}
