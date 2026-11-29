package audio

import (
	"fmt"
	"io"
	"time"
)

type decodedBlock interface {
	Frames() int
}

func framesInBlock(block decodedBlock) int {
	if block == nil {
		return 0
	}
	return block.Frames()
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
		nextBlock:  next,
		native:     native.Encoding,
		format:     format,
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
		}{
			&seekableDecoderSource[T]{
				s,
				seeker,
			},
			decoderDuration{
				frameCount,
				format.RateHz,
			},
		}, nil
	case seekable:
		return &seekableDecoderSource[T]{
			s,
			seeker,
		}, nil
	case counted:
		return struct {
			*decoderSource[T]
			decoderDuration
		}{
			s,
			decoderDuration{
				frameCount,
				format.RateHz,
			},
		}, nil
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
	total := dst.Frames()
	written := 0
	for written < total {
		if s.start == s.end {
			if s.terminal != nil {
				return written, s.terminal
			}
			block, err := s.nextBlock()
			frames := framesInBlock(block)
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
	switch b := block.(type) {
	case Buffer[int32]:
		return s.native.Kind != FloatPCM && validPlanes(b, channels, frames)
	case Buffer[float32]:
		return s.native == (Encoding{
			Kind: FloatPCM,
			Bits: 32,
		}) && validPlanes(b, channels, frames)
	case Buffer[float64]:
		return s.native == (Encoding{
			Kind: FloatPCM,
			Bits: 64,
		}) && validPlanes(b, channels, frames)
	default:
		return false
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
		switch block := s.block.(type) {
		case Buffer[float32]:
			copyPCM[T, float32](out, block[ch][start:end], s.conversion)
		case Buffer[float64]:
			copyPCM[T, float64](out, block[ch][start:end], s.conversion)
		case Buffer[int32]:
			if s.native.Kind == UnsignedPCM {
				copyPCM[T, uint32](out, block[ch][start:end], s.conversion)
			} else {
				copyPCM[T, int32](out, block[ch][start:end], s.conversion)
			}
		}
	}
}

type decoderDuration struct {
	frames int64
	rate   int
}

func (d decoderDuration) Duration() (time.Duration, bool) {
	return TimeAtFrame(d.frames, d.rate)
}

type seekableDecoderSource[T Sample] struct {
	*decoderSource[T]
	seeker FrameSeeker
}

func (s *seekableDecoderSource[T]) SeekFrame(frame int64) error {
	if err := s.seeker.SeekFrame(frame); err != nil {
		return err
	}
	s.block, s.start, s.end, s.terminal = nil, 0, 0, nil
	return nil
}
