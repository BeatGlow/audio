package media

import (
	"fmt"

	"github.com/BeatGlow/audio/tag"
)

// writerConfig holds the settings collected from WriterOptions.
type writerConfig struct {
	frames      int64
	framesKnown bool
	metadata    tag.Metadata
	strict      bool
}

// WriterOption configures a Writer.
type WriterOption func(*writerConfig) error

// WithFrameCount declares the exact number of input frames, including zero.
// The writer fails with ErrFrameCount when a write exceeds the count or Close
// finds fewer frames. A muxer that patches its length can then write it
// without a seekable destination.
func WithFrameCount(n int64) WriterOption {
	return func(c *writerConfig) error {
		if n < 0 {
			return fmt.Errorf("%w: %d", ErrFrameCount, n)
		}
		c.frames, c.framesKnown = n, true
		return nil
	}
}

// WithMetadata sets the metadata for the file. The codec and the container
// each store what they support. Keep lazy artwork readable until NewWriter
// returns.
func WithMetadata(m tag.Metadata) WriterOption {
	return func(c *writerConfig) error {
		c.metadata = m
		return nil
	}
}

// WithStrictMetadata makes NewWriter fail when the codec or container cannot
// store a requested metadata item.
func WithStrictMetadata() WriterOption {
	return func(c *writerConfig) error {
		c.strict = true
		return nil
	}
}
