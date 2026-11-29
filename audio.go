package audio

// Block represents one plane per channel, with one sample per frame.
// Decoder blocks borrow their planes until the next read, seek, or close.
type Block[T Sample] [][]T

// Frames reports the number of complete frames in the block.
func (b Block[T]) Frames() int { return Buffer[T](b).Samples() }

// BlockPlanes sets each plane to a view of a contiguous sample allocation.
// Consecutive planes start stride samples apart and each view has frames samples.
func BlockPlanes[T Sample](planes [][]T, samples []T, frames, stride int) Block[T] {
	for channel := range planes {
		start := channel * stride
		end := start + frames
		planes[channel] = samples[start:end:end]
	}
	return Block[T](planes)
}
