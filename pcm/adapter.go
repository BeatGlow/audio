package pcm

import (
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

func (r *sourceRead[T]) read(frames int) (int, error) {
	if frames == 0 {
		return 0, nil
	}
	frames = min(frames, r.stride)
	for ch := range r.planes {
		start := ch * r.stride
		r.planes[ch] = r.data[start : start+frames : start+frames]
	}
	n, err := r.source.ReadFrames(r.planes)
	if n < 0 || n > frames {
		return 0, errors.New("invalid PCM source frame count")
	}
	return n, err
}

func preserveSourceCapabilities[T, U audio.Sample](adapted audio.Source[T], upstream audio.Source[U]) audio.Source[T] {
	seeker, seeks := upstream.(audio.TimeSeeker)
	duration, reports := upstream.(audio.DurationSource)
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
