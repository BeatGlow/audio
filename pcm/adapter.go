package pcm

import (
	"context"
	"errors"

	"github.com/BeatGlow/audio"
)

type sourceRead[T audio.Sample] struct {
	source audio.Source[T]
	planes audio.Buffer[T]
	data   []T
	stride int
}

func newSourceRead[T audio.Sample](source audio.Source[T], channels int) sourceRead[T] {
	const blockFrames = 1024
	const blockSamples = 8192
	frames := max(1, min(blockFrames, blockSamples/channels))
	return sourceRead[T]{
		source: source,
		planes: make(audio.Buffer[T], channels),
		data:   make([]T, channels*frames),
		stride: frames,
	}
}

func (r *sourceRead[T]) read(frames int, readFrames func(audio.Buffer[T]) (int, error)) (int, error) {
	if frames == 0 {
		return 0, nil
	}
	frames = min(frames, r.stride)
	for ch := range r.planes {
		start := ch * r.stride
		r.planes[ch] = r.data[start : start+frames : start+frames]
	}
	n, err := readFrames(r.planes)
	if n < 0 || n > frames {
		return 0, errors.New("invalid PCM source frame count")
	}
	return n, err
}

func readSource[T audio.Sample](ctx context.Context, source audio.Source[T], dst audio.Buffer[T]) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if source, ok := source.(audio.ContextSource[T]); ok {
		return source.ReadFramesContext(ctx, dst)
	}
	return source.ReadFrames(dst)
}

type sourceAdapter[T audio.Sample] interface {
	audio.Source[T]
	readFramesContext(context.Context, audio.Buffer[T]) (int, error)
}

type contextAdapter[T audio.Sample] struct {
	sourceAdapter[T]
}

func (s contextAdapter[T]) ReadFramesContext(ctx context.Context, dst audio.Buffer[T]) (int, error) {
	return s.readFramesContext(ctx, dst)
}

func preserveSourceCapabilities[T, U audio.Sample](adapted sourceAdapter[T], upstream audio.Source[U], retainSeek bool) audio.Source[T] {
	seeker, seeks := upstream.(audio.TimeSeeker)
	duration, reports := upstream.(audio.DurationSource)
	seeks = seeks && retainSeek
	if _, contextual := upstream.(audio.ContextSource[U]); contextual {
		contextual := contextAdapter[T]{adapted}
		switch {
		case seeks && reports:
			return struct {
				audio.ContextSource[T]
				audio.TimeSeeker
				audio.DurationSource
			}{contextual, seeker, duration}
		case seeks:
			return struct {
				audio.ContextSource[T]
				audio.TimeSeeker
			}{contextual, seeker}
		case reports:
			return struct {
				audio.ContextSource[T]
				audio.DurationSource
			}{contextual, duration}
		default:
			return contextual
		}
	}
	switch {
	case seeks && reports:
		return struct {
			audio.Source[T]
			audio.TimeSeeker
			audio.DurationSource
		}{adapted, seeker, duration}
	case seeks:
		return struct {
			audio.Source[T]
			audio.TimeSeeker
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
