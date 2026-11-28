package audio

import (
	"context"

	"github.com/BeatGlow/audio/pcm"
)

// Mixer runs a fixed group of PCM sources into a sink.
type Mixer[T Sample] interface {
	PCMFormat() pcm.Format
	// Run mixes until the sources finish, an operation fails, or ctx is
	// canceled. Cancellation observed after I/O takes precedence over its
	// result, including EOF. Run drops any mix it has yet to write.
	//
	// Run calls pcm.ContextSource and pcm.ContextSink methods when available. For
	// other endpoints, the caller must arrange for pending I/O to return,
	// for example by canceling the transport context or closing a pipe.
	// Run neither closes endpoints nor waits for accepted frames to play.
	Run(ctx context.Context) error
}
