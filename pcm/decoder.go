package pcm

import (
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

type decoderSource[T audio.Sample] struct {
	decoder      codec.BlockDecoder
	native       audio.PCMEncoding
	format       audio.PCMFormat
	block        codec.Block
	start, end   int
	terminal     error
	nativeScale  float64
	nativeCenter float64
	outputScale  float64
	outputCenter float64
}

// SourceFromDecoder adapts a native codec cursor to caller-owned channel
// planes, converting only the encoding. Integer PCM is scaled about its
// midpoint, rounded to the nearest representable integer, and saturated.
// Floating-point output preserves headroom and nonfinite values. NaN maps to
// the silence code when converting to integer PCM.
//
// The caller owns the decoder and must keep it open and use it exclusively
// through the source until done reading. Duration and seeking are available
// when the decoder can report an exact frame count or seek to an exact frame.
func SourceFromDecoder[T audio.Sample](decoder codec.BlockDecoder, encoding audio.PCMEncoding) (audio.Source[T], error) {
	if decoder == nil {
		return nil, errors.New("PCM source requires a block decoder")
	}
	native := decoder.PCMFormat()
	if err := validateNativeFormat(native); err != nil {
		return nil, err
	}
	format := native.Clone()
	format.Encoding = encoding
	if err := audio.ValidatePCMFormat[T](format); err != nil {
		return nil, err
	}
	s := &decoderSource[T]{
		decoder: decoder, native: native.Encoding, format: format,
		nativeScale: math.Ldexp(1, 1-native.Encoding.Bits),
		outputScale: math.Ldexp(1, encoding.Bits-1),
	}
	if native.Encoding.Kind == audio.UnsignedPCM {
		s.nativeCenter = math.Ldexp(1, native.Encoding.Bits-1)
	}
	if encoding.Kind == audio.UnsignedPCM {
		s.outputCenter = s.outputScale
	}
	seeker, seekable := decoder.(codec.FrameSeeker)
	counter, counted := decoder.(codec.FrameCounter)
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

func validateNativeFormat(format audio.PCMFormat) error {
	switch format.Encoding.Kind {
	case audio.SignedPCM:
		return audio.ValidatePCMFormat[int32](format)
	case audio.UnsignedPCM:
		return audio.ValidatePCMFormat[uint32](format)
	case audio.FloatPCM:
		if format.Encoding.Bits == 32 {
			return audio.ValidatePCMFormat[float32](format)
		}
		return audio.ValidatePCMFormat[float64](format)
	default:
		return fmt.Errorf("%w: unsupported decoder encoding %+v", audio.ErrPCMFormat, format.Encoding)
	}
}

func (s *decoderSource[T]) PCMFormat() audio.PCMFormat { return s.format.Clone() }

func (s *decoderSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: decoder PCM buffer has wrong channel count", audio.ErrPCMFormat)
	}
	total := dst.Samples()
	written := 0
	for written < total {
		if s.start == s.end {
			if s.terminal != nil {
				return written, s.terminal
			}
			block, err := s.decoder.NextBlock()
			frames := block.Frames()
			if frames == 0 {
				if err == nil {
					err = io.ErrNoProgress
				}
				s.terminal = err
				return written, err
			}
			if !s.validBlock(block, frames) {
				s.terminal = fmt.Errorf("%w: malformed decoder block", audio.ErrPCMFormat)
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

func (s *decoderSource[T]) validBlock(block codec.Block, frames int) bool {
	channels := len(s.format.Layout)
	switch {
	case s.native.Kind != audio.FloatPCM:
		return len(block.Float32) == 0 && len(block.Float64) == 0 && validPlanes(block.Int32, channels, frames)
	case s.native.Bits == 32:
		return len(block.Int32) == 0 && len(block.Float64) == 0 && validPlanes(block.Float32, channels, frames)
	default:
		return len(block.Int32) == 0 && len(block.Float32) == 0 && validPlanes(block.Float64, channels, frames)
	}
}

func validPlanes[T int32 | float32 | float64](planes [][]T, channels, frames int) bool {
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

func (s *decoderSource[T]) copyFrames(dst audio.Buffer[T], offset, frames int) {
	start, end := s.start, s.start+frames
	floating := s.format.Encoding.Kind == audio.FloatPCM
	switch {
	case s.block.Float32 != nil:
		copyFloating(dst, offset, s.block.Float32, start, end, floating, s.outputScale, s.outputCenter)
	case s.block.Float64 != nil:
		copyFloating(dst, offset, s.block.Float64, start, end, floating, s.outputScale, s.outputCenter)
	case s.native.Kind == audio.UnsignedPCM:
		copyIntegers[uint32](dst, offset, s.block.Int32, start, end, s)
	default:
		copyIntegers[int32](dst, offset, s.block.Int32, start, end, s)
	}
}

func copyFloating[T audio.Sample, U float32 | float64](dst audio.Buffer[T], offset int, src [][]U, start, end int, floating bool, scale, center float64) {
	if floating {
		for ch := range dst {
			out := dst[ch][offset : offset+(end-start)]
			for i, sample := range src[ch][start:end] {
				out[i] = T(sample)
			}
		}
		return
	}
	for ch := range dst {
		out := dst[ch][offset : offset+(end-start)]
		for i, sample := range src[ch][start:end] {
			if math.IsNaN(float64(sample)) {
				out[i] = T(center)
			} else {
				out[i] = T(roundPCM(float64(sample)*scale, scale, center))
			}
		}
	}
}

func copyIntegers[U int32 | uint32, T audio.Sample](dst audio.Buffer[T], offset int, src [][]int32, start, end int, s *decoderSource[T]) {
	switch {
	case s.native == s.format.Encoding:
		for ch := range dst {
			out := dst[ch][offset : offset+(end-start)]
			for i, sample := range src[ch][start:end] {
				out[i] = T(U(sample))
			}
		}
	case s.format.Encoding.Kind == audio.FloatPCM:
		for ch := range dst {
			out := dst[ch][offset : offset+(end-start)]
			for i, sample := range src[ch][start:end] {
				out[i] = T((float64(U(sample)) - s.nativeCenter) * s.nativeScale)
			}
		}
	default:
		scale := s.nativeScale * s.outputScale
		for ch := range dst {
			out := dst[ch][offset : offset+(end-start)]
			for i, sample := range src[ch][start:end] {
				value := (float64(U(sample)) - s.nativeCenter) * scale
				out[i] = T(roundPCM(value, s.outputScale, s.outputCenter))
			}
		}
	}
}

func roundPCM(value, scale, center float64) float64 {
	return min(max(math.Round(value), -scale), scale-1) + center
}

type decoderDuration struct {
	frames int64
	rate   int
}

func (d decoderDuration) Duration() (time.Duration, bool) {
	return pcmformat.TimeAtFrame(d.frames, d.rate)
}

type seekableDecoderSource[T audio.Sample] struct {
	*decoderSource[T]
	seeker codec.FrameSeeker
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
	if err := s.seeker.SeekFrame(frame); err != nil {
		return 0, err
	}
	s.block, s.start, s.end, s.terminal = codec.Block{}, 0, 0, nil
	return actual, nil
}
