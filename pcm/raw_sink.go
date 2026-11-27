package pcm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
)

type rawSink[T audio.Sample] struct {
	writer io.Writer
	format audio.PCMFormat
	order  binary.ByteOrder
	width  int
	little bool
	stride int
	buffer []byte
}

// NewRawSink writes interleaved PCM in the requested byte order. Integer
// samples occupy 8, 16, 24, or 32 bits. The caller owns the writer.
func NewRawSink[T audio.Sample](w io.Writer, format audio.PCMFormat, order binary.ByteOrder) (audio.Sink[T], error) {
	if w == nil || order == nil {
		return nil, errors.New("raw PCM requires a writer and byte order")
	}
	width, stride, err := rawGeometry[T](format)
	if err != nil {
		return nil, err
	}
	return &rawSink[T]{writer: w, format: format.Clone(), order: order, width: width, little: order.Uint16([]byte{1, 0}) == 1, stride: stride}, nil
}

func (s *rawSink[T]) PCMFormat() audio.PCMFormat { return s.format.Clone() }

func (s *rawSink[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
	if src.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: raw PCM buffer has wrong channel count", audio.ErrPCMFormat)
	}
	frames := min(src.Samples(), max(1, (32<<10)/s.stride))
	if frames == 0 {
		return 0, nil
	}
	size := frames * s.stride
	if cap(s.buffer) < size {
		s.buffer = make([]byte, size)
	}
	for ch, plane := range src {
		dst := s.buffer[ch*s.width:]
		for i, value := range plane[:frames] {
			offset := i * s.stride
			s.encode(dst[offset:offset+s.width], value)
		}
	}
	n, err := s.writer.Write(s.buffer[:size])
	if n < 0 || n > size {
		return 0, errors.New("invalid raw PCM writer byte count")
	}
	if n < size && err == nil {
		err = io.ErrShortWrite
	}
	return n / s.stride, err
}

func (s *rawSink[T]) encode(dst []byte, sample T) {
	encoding := s.format.Encoding
	if encoding.Kind == audio.FloatPCM {
		if len(dst) == 4 {
			s.order.PutUint32(dst, math.Float32bits(float32(sample)))
		} else {
			s.order.PutUint64(dst, math.Float64bits(float64(sample)))
		}
		return
	}
	value := uint32(sample)
	switch len(dst) {
	case 1:
		dst[0] = byte(value)
	case 2:
		s.order.PutUint16(dst, uint16(value))
	case 3:
		if s.little {
			dst[0], dst[1], dst[2] = byte(value), byte(value>>8), byte(value>>16)
		} else {
			dst[0], dst[1], dst[2] = byte(value>>16), byte(value>>8), byte(value)
		}
	default:
		s.order.PutUint32(dst, value)
	}
}
