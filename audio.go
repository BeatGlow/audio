package audio

// Block represents one plane per channel, with one sample per frame.
// Decoder blocks borrow their planes until the next read, seek, or close.
type Block[T Sample] [][]T

// Frames reports the number of complete frames in the block.
func (b Block[T]) Frames() int { return Buffer[T](b).Samples() }
