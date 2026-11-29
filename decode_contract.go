package audio

// BlockDecoder pulls typed planar PCM on the caller's goroutine.
type BlockDecoder[T Sample] interface {
	PCMFormat() Format

	// NextBlock returns a nonempty block or a terminal error. End of input
	// is reported as io.EOF.
	NextBlock() (Block[T], error)

	// Close releases decoder resources. The caller owns the input.
	Close() error
}

// FrameCounter reports the decoded presentation frame count when known.
type FrameCounter interface {
	FrameCount() (int64, bool)
}

// FrameSeeker seeks to an exact, zero-based presentation frame. Seeking to
// the frame count positions the decoder at the end of the input.
type FrameSeeker interface {
	SeekFrame(int64) error
}
