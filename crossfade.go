package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// Crossfade returns a source that plays a, then b, overlapping the last
// frames of a with the first frames of b by an equal-power fade. The two
// sources must have the same format, or Crossfade returns [ErrFormat].
//
// The overlap is min(frames, length of a) frames. Over frame j of the overlap
// of M frames, a has gain cos(pi/2 (j+1/2)/M) and b has gain
// sin(pi/2 (j+1/2)/M), so the squared gains add to 1 (the constant-power law
// of U. Zolzer (ed.), DAFX, 2nd ed., Wiley, 2011). If b is shorter than the
// overlap, b counts as silent after its end. The result has
// len(a)+len(b)-M frames when b covers the overlap.
//
// The source holds back frames frames of a, so its reads run that far ahead
// of a. Integer PCM is mixed in float64 around the unsigned centre, rounded
// like [ConvertSource] and saturated. The result implements
// [ContextSource], which interrupts between reads of a and b unless they
// are context sources themselves. A source error other than [io.EOF] is
// returned with the frames before it, and the next read reads the source
// again.
func Crossfade[T Sample](a, b Source[T], frames int) (Source[T], error) {
	if a == nil || b == nil {
		return nil, fmt.Errorf("%w: crossfade requires two sources", ErrFormat)
	}
	if frames < 0 {
		return nil, fmt.Errorf("%w: negative crossfade length %d", ErrFormat, frames)
	}
	format := a.PCMFormat().Clone()
	if err := ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if !format.Equal(b.PCMFormat()) {
		return nil, fmt.Errorf("%w: crossfade sources differ in format", ErrFormat)
	}
	s := &crossfadeSource[T]{a: a, b: b, format: format, m: frames}
	s.integer = format.Encoding.Kind != FloatPCM
	if s.integer {
		s.center, s.scale = pcmLevel(format.Encoding)
	}
	s.ring = NewBuffer[T](len(format.Layout), frames)
	return s, nil
}

type crossfadeSource[T Sample] struct {
	a, b          Source[T]
	format        Format
	m             int
	integer       bool
	scale, center float64

	ring   Buffer[T] // the last frames of a, as a circular buffer
	filled int       // frames in the ring, at most m
	pos    int       // ring index of the oldest frame
	aDone  bool
	fade   []float64 // fade table of the overlap
	j      int       // overlap frames mixed so far
	bDone  bool
	scr    Buffer[T]
}

func (s *crossfadeSource[T]) PCMFormat() Format { return s.format.Clone() }

func (s *crossfadeSource[T]) ReadFrames(dst Buffer[T]) (int, error) {
	return s.read(context.Background(), dst)
}

func (s *crossfadeSource[T]) ReadFramesContext(ctx context.Context, dst Buffer[T]) (int, error) {
	if ctx == nil {
		return 0, ErrNilContext
	}
	return s.read(ctx, dst)
}

func (s *crossfadeSource[T]) scratch(frames int) Buffer[T] {
	if s.scr.Frames() < frames {
		s.scr = NewBuffer[T](len(s.format.Layout), frames)
	}
	out := make(Buffer[T], len(s.scr))
	for ch := range out {
		out[ch] = s.scr[ch][:frames]
	}
	return out
}

func (s *crossfadeSource[T]) read(ctx context.Context, dst Buffer[T]) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: crossfade buffer has wrong channel count", ErrFormat)
	}
	frames := dst.Frames()
	written := 0
	for written < frames {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		var n int
		var err error
		if !s.aDone {
			n, err = s.readA(ctx, dst, written, frames-written)
		} else {
			n, err = s.readB(ctx, dst, written, frames-written)
		}
		written += n
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

// readA passes frames of a through the ring and returns the frames it wrote
// to dst. It switches to the overlap at the end of a.
func (s *crossfadeSource[T]) readA(ctx context.Context, dst Buffer[T], at, room int) (int, error) {
	in := s.scratch(room)
	n, err := readSource(ctx, s.a, in)
	if n < 0 || n > room {
		return 0, fmt.Errorf("%w: invalid crossfade source frame count %d", ErrFormat, n)
	}
	out := 0
	for i := range n {
		if s.m == 0 {
			for ch := range dst {
				dst[ch][at+out] = in[ch][i]
			}
			out++
			continue
		}
		if s.filled < s.m {
			for ch := range in {
				s.ring[ch][s.filled] = in[ch][i]
			}
			s.filled++
			continue
		}
		for ch := range dst {
			dst[ch][at+out] = s.ring[ch][s.pos]
			s.ring[ch][s.pos] = in[ch][i]
		}
		s.pos = (s.pos + 1) % s.m
		out++
	}
	if errors.Is(err, io.EOF) {
		s.aDone, err = true, nil
		s.fade = chainFade(s.filled)
	}
	return out, err
}

// readB mixes b into the held frames of a, then passes b through.
func (s *crossfadeSource[T]) readB(ctx context.Context, dst Buffer[T], at, room int) (int, error) {
	held := s.filled - s.j
	if s.bDone && held == 0 {
		return 0, io.EOF
	}
	n := 0
	var err error
	in := s.scratch(room)
	if !s.bDone {
		n, err = readSource(ctx, s.b, in)
		if n < 0 || n > room {
			return 0, fmt.Errorf("%w: invalid crossfade source frame count %d", ErrFormat, n)
		}
		if errors.Is(err, io.EOF) {
			s.bDone, err = true, nil
		}
	}
	out := n
	if s.bDone {
		// Once b has ended, the held frames of a play on to the end of the overlap.
		out = min(room, max(n, held))
	}
	for i := 0; i < out; i++ {
		x := s.j + i
		for ch := range dst {
			var bv float64
			if i < n {
				bv = float64(in[ch][i]) - s.center
			}
			v := bv
			if x < s.filled {
				av := float64(s.ring[ch][(s.pos+x)%max(s.m, 1)]) - s.center
				v = s.fade[s.filled-1-x]*av + s.fade[x]*bv
			}
			dst[ch][at+i] = s.pack(v)
		}
	}
	s.j = min(s.filled, s.j+out)
	return out, err
}

func (s *crossfadeSource[T]) pack(v float64) T {
	if s.integer {
		return T(roundPCM(v, s.scale, s.center))
	}
	return T(v)
}
