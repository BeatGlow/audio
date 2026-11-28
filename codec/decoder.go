package codec

import "github.com/BeatGlow/audio/pcm"

// Block holds borrowed, read-only planar PCM. Exactly one field holds samples.
// A block stays valid until the next call to NextBlock, SeekFrame, or Close.
// Integer samples are right-justified and retain their sign or unsigned code.
type Block struct {
	Int32   [][]int32
	Float32 [][]float32
	Float64 [][]float64
}

// Frames reports the number of frames in the block.
func (b Block) Frames() int {
	switch {
	case len(b.Int32) != 0:
		return len(b.Int32[0])
	case len(b.Float32) != 0:
		return len(b.Float32[0])
	case len(b.Float64) != 0:
		return len(b.Float64[0])
	default:
		return 0
	}
}

// BlockDecoder pulls planar PCM synchronously on one goroutine at a time.
type BlockDecoder interface {
	PCMFormat() pcm.Format

	// NextBlock returns a nonempty block or a terminal error. End of input
	// is reported as io.EOF.
	NextBlock() (Block, error)

	// Close releases decoder resources. The caller owns the input.
	Close() error
}

// Decoder pulls PCM and reports metadata on the caller's goroutine.
type Decoder interface {
	BlockDecoder

	// Metadata returns the latest snapshot, including any leading file tags.
	Metadata() Metadata

	// TakeMetadataUpdates drains pending updates in presentation order.
	// A caller that falls behind receives a coalesced snapshot.
	TakeMetadataUpdates() []MetadataUpdate
}

// FrameCounter is an optional decoder capability. FrameCount reports the
// decoded presentation frame count and whether it is known.
type FrameCounter interface {
	FrameCount() (int64, bool)
}

// FrameSeeker is an optional decoder capability. SeekFrame moves to an exact,
// zero-based presentation frame. Seeking to the frame count positions the
// decoder at the end of the input.
type FrameSeeker interface {
	SeekFrame(int64) error
}
