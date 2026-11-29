package audio

import "errors"

// ErrNilContext reports that an operation requires a non-nil context.
var ErrNilContext = errors.New("audio: nil context")

// BufferPlanes sets each plane to a view of a contiguous sample allocation.
// Consecutive planes start stride samples apart and each view has frames samples.
func BufferPlanes[T Sample](planes [][]T, samples []T, frames, stride int) Buffer[T] {
	for channel := range planes {
		start := channel * stride
		end := start + frames
		planes[channel] = samples[start:end:end]
	}
	return Buffer[T](planes)
}
