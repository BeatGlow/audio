package filter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/BeatGlow/audio"
)

// Delay presents d of silence followed by the PCM of src, in the same format.
// The delay is rounded to the nearest whole frame, and a delay of zero frames
// returns src. Silence is the zero level of the encoding, which is the
// midpoint for unsigned PCM. Frame counts and errors from src pass through, so
// the delayed signal ends with all of src.
//
// The result implements [audio.ContextSource], [audio.FrameSeeker] and
// [audio.DurationSource] when src does. Seek positions and the duration include
// the delay. The caller owns src and must read or seek it through the result
// while it is in use.
func Delay[T audio.Sample](src audio.Source[T], d time.Duration) (audio.Source[T], error) {
	if src == nil {
		return nil, errors.New("filter: delay requires a source")
	}
	if d < 0 {
		return nil, errors.New("filter: delay cannot be negative")
	}
	format := src.PCMFormat().Clone()
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	frames := math.Round(d.Seconds() * float64(format.RateHz))
	if frames >= math.MaxInt64 {
		return nil, errors.New("filter: delay is too long")
	}
	if frames == 0 {
		return src, nil
	}

	s := &delaySource[T]{
		source:    src,
		format:    format,
		delay:     int64(frames),
		remaining: int64(frames),
	}
	if format.Encoding.Kind == audio.UnsignedPCM {
		s.silence = T(uint64(1) << (format.Encoding.Bits - 1))
	}
	return s.withCapabilities(), nil
}

type delaySource[T audio.Sample] struct {
	source    audio.Source[T]
	format    audio.Format
	silence   T
	delay     int64 // Length of the leading silence in frames.
	remaining int64 // Silent frames left before reading source.
}

func (s *delaySource[T]) PCMFormat() audio.Format { return s.format.Clone() }

func (s *delaySource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	return s.readFrames(dst, s.source.ReadFrames)
}

func (s *delaySource[T]) readFrames(dst audio.Buffer[T], read func(audio.Buffer[T]) (int, error)) (int, error) {
	if dst.Channels() != len(s.format.Layout) {
		return 0, fmt.Errorf("%w: delay buffer has wrong channel count", audio.ErrFormat)
	}
	if s.remaining == 0 {
		n, err := read(dst)
		if n < 0 || n > dst.Frames() {
			return 0, errors.New("filter: invalid PCM source frame count")
		}
		return n, err
	}
	// A read ends with the silence, so source errors keep their frame counts.
	n := int(min(int64(dst.Frames()), s.remaining))
	for _, plane := range dst {
		for i := range plane[:n] {
			plane[i] = s.silence
		}
	}
	s.remaining -= int64(n)
	return n, nil
}

type contextDelaySource[T audio.Sample] struct {
	*delaySource[T]
	source audio.ContextSource[T]
}

func (s contextDelaySource[T]) ReadFramesContext(ctx context.Context, dst audio.Buffer[T]) (int, error) {
	if ctx == nil {
		return 0, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return s.readFrames(dst, func(buffer audio.Buffer[T]) (int, error) {
		return s.source.ReadFramesContext(ctx, buffer)
	})
}

type delaySeeker[T audio.Sample] struct {
	delayed *delaySource[T]
	source  audio.FrameSeeker
}

func (s delaySeeker[T]) SeekFrame(frame int64) error {
	if frame < 0 {
		return errors.New("filter: negative delay seek position")
	}
	if err := s.source.SeekFrame(max(0, frame-s.delayed.delay)); err != nil {
		return err
	}
	s.delayed.remaining = max(0, s.delayed.delay-frame)
	return nil
}

type delayDuration struct {
	source audio.DurationSource
	delay  time.Duration
}

func (s delayDuration) Duration() (time.Duration, bool) {
	duration, known := s.source.Duration()
	if !known || duration > math.MaxInt64-s.delay {
		return 0, false
	}
	return duration + s.delay, true
}

// withCapabilities exposes the optional interfaces of the upstream source.
func (s *delaySource[T]) withCapabilities() audio.Source[T] {
	var adapted audio.Source[T] = s
	if source, ok := s.source.(audio.ContextSource[T]); ok {
		adapted = contextDelaySource[T]{s, source}
	}
	contextual, cancels := adapted.(audio.ContextSource[T])
	native, seeks := s.source.(audio.FrameSeeker)
	seeker := delaySeeker[T]{s, native}
	timed, reports := s.source.(audio.DurationSource)
	// A delay too long to express as a duration leaves the total unknown.
	delay, ok := audio.TimeAtFrame(s.delay, s.format.RateHz)
	if !ok {
		delay = math.MaxInt64
	}
	duration := delayDuration{timed, delay}

	switch {
	case cancels && seeks && reports:
		return struct {
			audio.ContextSource[T]
			audio.FrameSeeker
			audio.DurationSource
		}{contextual, seeker, duration}
	case cancels && seeks:
		return struct {
			audio.ContextSource[T]
			audio.FrameSeeker
		}{contextual, seeker}
	case cancels && reports:
		return struct {
			audio.ContextSource[T]
			audio.DurationSource
		}{contextual, duration}
	case seeks && reports:
		return struct {
			audio.Source[T]
			audio.FrameSeeker
			audio.DurationSource
		}{adapted, seeker, duration}
	case seeks:
		return struct {
			audio.Source[T]
			audio.FrameSeeker
		}{adapted, seeker}
	case reports:
		return struct {
			audio.Source[T]
			audio.DurationSource
		}{adapted, duration}
	default:
		return adapted
	}
}
