package audio

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

type decodedBlock struct {
	Int32   [][]int32
	Float32 [][]float32
	Float64 [][]float64
}

func (b decodedBlock) Frames() int {
	switch {
	case len(b.Int32) > 0:
		return len(b.Int32[0])
	case len(b.Float32) > 0:
		return len(b.Float32[0])
	case len(b.Float64) > 0:
		return len(b.Float64[0])
	default:
		return 0
	}
}

type decoderSource[T Sample] struct {
	nextBlock  func() (decodedBlock, error)
	native     Encoding
	format     Format
	block      decodedBlock
	start, end int
	terminal   error
	conversion pcmConversion
}

// SourceFromDecoder adapts a typed decoder to caller-owned channel planes.
// The decoder remains caller-owned. Its seek and duration capabilities are
// preserved. The encoding specifies the sample representation in the planes.
func SourceFromDecoder[T, From Sample](decoder BlockDecoder[From], encoding Encoding) (Source[T], error) {
	if decoder == nil {
		return nil, errors.New("PCM source requires a block decoder")
	}
	format := decoder.PCMFormat()
	if err := ValidateFormat[From](format); err != nil {
		return nil, err
	}
	var codes [][]int32
	var floats32 [][]float32
	var floats64 [][]float64
	next := func() (decodedBlock, error) {
		block, err := decoder.NextBlock()
		if len(block) == 0 {
			return decodedBlock{}, err
		}
		switch block := any(block).(type) {
		case Block[float32]:
			return decodedBlock{Float32: block}, err
		case Block[float64]:
			return decodedBlock{Float64: block}, err
		case Block[int32]:
			return decodedBlock{Int32: block}, err
		}
		switch format.Encoding {
		case (Encoding{Kind: FloatPCM, Bits: 32}):
			floats32 = castBlock(floats32, block)
			return decodedBlock{Float32: floats32}, err
		case (Encoding{Kind: FloatPCM, Bits: 64}):
			floats64 = castBlock(floats64, block)
			return decodedBlock{Float64: floats64}, err
		default:
			codes = castBlock(codes, block)
			return decodedBlock{Int32: codes}, err
		}
	}
	return newDecoderSource[T](decoder, format, next, encoding)
}

func castBlock[To, From Sample](dst [][]To, block Block[From]) [][]To {
	if len(dst) != len(block) {
		dst = make([][]To, len(block))
	}
	for ch, plane := range block {
		if cap(dst[ch]) < len(plane) {
			dst[ch] = make([]To, len(plane))
		}
		dst[ch] = dst[ch][:len(plane)]
		for i, sample := range plane {
			dst[ch][i] = To(sample)
		}
	}
	return dst
}

func newDecoderSource[T Sample](decoder any, native Format, next func() (decodedBlock, error), encoding Encoding) (Source[T], error) {
	if err := validateNativeFormat(native); err != nil {
		return nil, err
	}
	format := native.Clone()
	format.Encoding = encoding
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	s := &decoderSource[T]{
		nextBlock: next,
		native:    native.Encoding, format: format,
		conversion: newPCMConversion(native.Encoding, encoding),
	}
	seeker, seekable := decoder.(FrameSeeker)
	counter, counted := decoder.(FrameCounter)
	var frameCount int64
	if counted {
		frameCount, counted = counter.FrameCount()
		counted = counted && frameCount >= 0
	}
	switch {
	case counted && seekable:
		return struct {
			*seekableDecoderSource[T]
			decoderDuration
		}{&seekableDecoderSource[T]{s, seeker}, decoderDuration{frameCount, format.RateHz}}, nil
	case seekable:
		return &seekableDecoderSource[T]{s, seeker}, nil
	case counted:
		return struct {
			*decoderSource[T]
			decoderDuration
		}{s, decoderDuration{frameCount, format.RateHz}}, nil
	default:
		return s, nil
	}
}

func validateNativeFormat(format Format) error {
	switch format.Encoding.Kind {
	case SignedPCM:
		return ValidateFormat[int32](format)
	case UnsignedPCM:
		return ValidateFormat[uint32](format)
	case FloatPCM:
		if format.Encoding.Bits == 32 {
			return ValidateFormat[float32](format)
		}
		return ValidateFormat[float64](format)
	default:
		return fmt.Errorf("%w: unsupported decoder encoding %+v", ErrFormat, format.Encoding)
	}
}

func (s *decoderSource[T]) PCMFormat() Format { return s.format.Clone() }

func (s *decoderSource[T]) ReadFrames(dst Buffer[T]) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: decoder PCM buffer has wrong channel count", ErrFormat)
	}
	total := dst.Samples()
	written := 0
	for written < total {
		if s.start == s.end {
			if s.terminal != nil {
				return written, s.terminal
			}
			block, err := s.nextBlock()
			frames := block.Frames()
			if frames == 0 {
				if err == nil {
					err = io.ErrNoProgress
				}
				s.terminal = err
				return written, err
			}
			if !s.validBlock(block, frames) {
				s.terminal = fmt.Errorf("%w: malformed decoder block", ErrFormat)
				return written, s.terminal
			}
			s.block, s.start, s.end, s.terminal = block, 0, frames, err
		}
		count := min(total-written, s.end-s.start)
		s.copyFrames(dst, written, count)
		written += count
		s.start += count
	}
	return written, nil
}

func (s *decoderSource[T]) validBlock(block decodedBlock, frames int) bool {
	channels := len(s.format.Layout)
	switch {
	case s.native.Kind != FloatPCM:
		return len(block.Float32) == 0 && len(block.Float64) == 0 && validPlanes(block.Int32, channels, frames)
	case s.native.Bits == 32:
		return len(block.Int32) == 0 && len(block.Float64) == 0 && validPlanes(block.Float32, channels, frames)
	default:
		return len(block.Int32) == 0 && len(block.Float32) == 0 && validPlanes(block.Float64, channels, frames)
	}
}

func validPlanes[T Sample](planes [][]T, channels, frames int) bool {
	if len(planes) != channels {
		return false
	}
	for _, plane := range planes {
		if len(plane) != frames {
			return false
		}
	}
	return true
}

func (s *decoderSource[T]) copyFrames(dst Buffer[T], offset, frames int) {
	start, end := s.start, s.start+frames
	for ch, plane := range dst {
		out := plane[offset : offset+frames]
		switch {
		case s.block.Float32 != nil:
			copyPCM[T, float32](out, s.block.Float32[ch][start:end], s.conversion)
		case s.block.Float64 != nil:
			copyPCM[T, float64](out, s.block.Float64[ch][start:end], s.conversion)
		case s.native.Kind == UnsignedPCM:
			copyPCM[T, uint32](out, s.block.Int32[ch][start:end], s.conversion)
		default:
			copyPCM[T, int32](out, s.block.Int32[ch][start:end], s.conversion)
		}
	}
}

type decoderDuration struct {
	frames int64
	rate   int
}

func (d decoderDuration) Duration() (time.Duration, bool) {
	return pcmformat.TimeAtFrame(d.frames, d.rate)
}

type seekableDecoderSource[T Sample] struct {
	*decoderSource[T]
	seeker FrameSeeker
}

func (s *seekableDecoderSource[T]) SeekTime(at time.Duration) (time.Duration, error) {
	frame, ok := pcmformat.FrameAt(at, s.format.RateHz)
	if !ok {
		return 0, errors.New("invalid decoder seek time")
	}
	actual, ok := pcmformat.TimeAtFrame(frame, s.format.RateHz)
	if !ok {
		return 0, errors.New("decoder seek time overflow")
	}
	if err := s.SeekFrame(frame); err != nil {
		return 0, err
	}
	return actual, nil
}

func (s *seekableDecoderSource[T]) SeekFrame(frame int64) error {
	if err := s.seeker.SeekFrame(frame); err != nil {
		return err
	}
	s.block, s.start, s.end, s.terminal = decodedBlock{}, 0, 0, nil
	return nil
}
