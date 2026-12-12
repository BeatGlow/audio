package driver

import (
	"fmt"

	"github.com/BeatGlow/audio"
)

// newSink writes T straight to the stream when it opened T's encoding and
// converts each block otherwise.
func newSink[T audio.Sample](p *playback, s stream, format audio.Format, backendEnc audio.Encoding, gen uint64) (audio.Sink[T], error) {
	hint := s.PreferredBlockFrames()
	if backendEnc == format.Encoding {
		if out, ok := s.Sink().(audio.Sink[T]); ok {
			return &directSink[T]{p: p, gen: gen, format: format, out: out, hint: hint}, nil
		}
	}
	switch out := s.Sink().(type) {
	case audio.Sink[int16]:
		return newConvertSink[T](p, out, format, backendEnc, gen, hint)
	case audio.Sink[int32]:
		return newConvertSink[T](p, out, format, backendEnc, gen, hint)
	case audio.Sink[float32]:
		return newConvertSink[T](p, out, format, backendEnc, gen, hint)
	}
	return nil, fmt.Errorf("%w: unsupported playback stream %T", audio.ErrFormat, s.Sink())
}

type directSink[T audio.Sample] struct {
	p      *playback
	gen    uint64
	format audio.Format
	out    audio.Sink[T]
	hint   int
}

func (s *directSink[T]) PCMFormat() audio.Format   { return s.format.Clone() }
func (s *directSink[T]) PreferredBlockFrames() int { return s.hint }

func (s *directSink[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
	drops, err := s.p.beginWrite(s.gen)
	if err != nil {
		return 0, err
	}
	n, err := s.out.WriteFrames(src)
	return n, s.p.dropped(drops, err)
}

type convertSink[T, B audio.Sample] struct {
	p       *playback
	gen     uint64
	format  audio.Format
	out     audio.Sink[B]
	hint    int
	from    audio.Encoding
	to      audio.Encoding
	widen   bool
	wide    audio.Buffer[int32]
	scratch audio.Buffer[B]
}

func newConvertSink[T, B audio.Sample](
	p *playback, out audio.Sink[B], format audio.Format, to audio.Encoding, gen uint64, hint int,
) (audio.Sink[T], error) {
	s := &convertSink[T, B]{p: p, gen: gen, format: format, out: out, hint: hint, from: format.Encoding, to: to}
	switch any(audio.Buffer[T](nil)).(type) {
	case audio.Buffer[int32], audio.Buffer[float32], audio.Buffer[float64]:
	default:
		// ConvertBlock reads int32 planes for integer blocks of other types.
		if format.Encoding.Kind == audio.FloatPCM {
			return nil, fmt.Errorf("%w: cannot convert float blocks of %T", audio.ErrFormat, *new(T))
		}
		s.widen = true
	}
	return s, nil
}

func (s *convertSink[T, B]) PCMFormat() audio.Format   { return s.format.Clone() }
func (s *convertSink[T, B]) PreferredBlockFrames() int { return s.hint }

func (s *convertSink[T, B]) WriteFrames(src audio.Buffer[T]) (int, error) {
	drops, err := s.p.beginWrite(s.gen)
	if err != nil {
		return 0, err
	}
	var block audio.Block = src
	if s.widen {
		s.wide = widenBlock(s.wide, src)
		block = s.wide
	}
	converted, err := audio.ConvertBlock(s.scratch, block, s.from, s.to)
	if err != nil {
		return 0, err
	}
	s.scratch = converted
	n, err := s.out.WriteFrames(converted)
	return n, s.p.dropped(drops, err)
}

// widenBlock copies integer planes into int32 planes, reusing dst.
func widenBlock[T audio.Sample](dst audio.Buffer[int32], src audio.Buffer[T]) audio.Buffer[int32] {
	frames := src.Frames()
	if cap(dst) >= len(src) {
		dst = dst[:len(src)]
	} else {
		dst = make(audio.Buffer[int32], len(src))
	}
	for ch, plane := range src {
		if cap(dst[ch]) < frames {
			dst[ch] = make([]int32, frames)
		}
		dst[ch] = dst[ch][:frames]
		for i, v := range plane[:frames] {
			dst[ch][i] = int32(v)
		}
	}
	return dst
}
