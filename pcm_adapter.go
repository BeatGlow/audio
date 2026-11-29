package audio

import (
	"context"
	"errors"
)

type sourceRead[T Sample] struct {
	source Source[T]
	planes Buffer[T]
	data   []T
	stride int
}

func newSourceRead[T Sample](source Source[T], channels int) sourceRead[T] {
	const blockFrames = 1024
	const blockSamples = 8192
	frames := max(1, min(blockFrames, blockSamples/channels))
	return sourceRead[T]{
		source: source,
		planes: make(Buffer[T], channels),
		data:   make([]T, channels*frames),
		stride: frames,
	}
}

func (r *sourceRead[T]) read(frames int, readFrames func(Buffer[T]) (int, error)) (int, error) {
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

func readSource[T Sample](ctx context.Context, source Source[T], dst Buffer[T]) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if source, ok := source.(ContextSource[T]); ok {
		return source.ReadFramesContext(ctx, dst)
	}
	return source.ReadFrames(dst)
}

type sourceAdapter[T Sample] interface {
	Source[T]
	readFramesContext(context.Context, Buffer[T]) (int, error)
}

type contextAdapter[T Sample] struct {
	sourceAdapter[T]
}

func (s contextAdapter[T]) ReadFramesContext(ctx context.Context, dst Buffer[T]) (int, error) {
	return s.readFramesContext(ctx, dst)
}

func preserveSourceCapabilities[T, U Sample](adapted sourceAdapter[T], upstream Source[U], retainSeek bool) Source[T] {
	seeker, seeks := upstream.(TimeSeeker)
	duration, reports := upstream.(DurationSource)
	seeks = seeks && retainSeek
	if _, contextual := upstream.(ContextSource[U]); contextual {
		contextual := contextAdapter[T]{adapted}
		switch {
		case seeks && reports:
			return struct {
				ContextSource[T]
				TimeSeeker
				DurationSource
			}{
				contextual,
				seeker,
				duration,
			}
		case seeks:
			return struct {
				ContextSource[T]
				TimeSeeker
			}{
				contextual,
				seeker,
			}
		case reports:
			return struct {
				ContextSource[T]
				DurationSource
			}{
				contextual,
				duration,
			}
		default:
			return contextual
		}
	}
	switch {
	case seeks && reports:
		return struct {
			Source[T]
			TimeSeeker
			DurationSource
		}{
			adapted,
			seeker,
			duration,
		}
	case seeks:
		return struct {
			Source[T]
			TimeSeeker
		}{
			adapted,
			seeker,
		}
	case reports:
		return struct {
			Source[T]
			DurationSource
		}{
			adapted,
			duration,
		}
	default:
		return adapted
	}
}
