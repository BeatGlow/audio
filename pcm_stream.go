package audio

import (
	"context"
	"time"
)

// Source generates PCM in caller-owned channel planes. ReadFrames returns the
// valid frame count, which may be positive with an error. The source may reuse
// its own state as soon as the read returns.
type Source[T Sample] interface {
	PCMFormat() PCMFormat
	ReadFrames(dst Buffer[T]) (int, error)
}

// ContextSource is a source whose pending reads can be interrupted by context
// cancellation. ReadFramesContext uses the same buffer and frame-count rules
// as Source.ReadFrames. A blocked read must return when ctx is canceled,
// without requiring the caller to close the source.
type ContextSource[T Sample] interface {
	Source[T]
	ReadFramesContext(ctx context.Context, dst Buffer[T]) (int, error)
}

// Sink consumes PCM channel planes. WriteFrames may accept a prefix and returns
// the number of frames accepted. The sink reads the planes only during the call.
type Sink[T Sample] interface {
	PCMFormat() PCMFormat
	WriteFrames(src Buffer[T]) (int, error)
}

// ContextSink is a sink whose pending writes can be interrupted by context
// cancellation. WriteFramesContext reports frames accepted before it stopped.
// Any accepted frames remain owned by the sink.
type ContextSink[T Sample] interface {
	Sink[T]
	WriteFramesContext(ctx context.Context, src Buffer[T]) (int, error)
}

// Mixer runs a fixed group of PCM sources into a sink.
type Mixer[T Sample] interface {
	PCMFormat() PCMFormat
	// Run mixes until the sources finish, an operation fails, or ctx is
	// canceled. Cancellation observed after I/O takes precedence over its
	// result, including EOF. Run drops any mix it has yet to write.
	//
	// Run calls ContextSource and ContextSink methods when available. For
	// other endpoints, the caller must arrange for pending I/O to return,
	// for example by canceling the transport context or closing a pipe.
	// Run neither closes endpoints nor waits for accepted frames to play.
	Run(ctx context.Context) error
}

// BlockSizeHint allows a sink to suggest a preferred write size in frames.
type BlockSizeHint interface {
	PreferredBlockFrames() int
}

// TimeSeeker seeks to a position on the source's presented audio timeline.
type TimeSeeker interface {
	SeekTime(at time.Duration) (actual time.Duration, err error)
}

// DurationSource reports the presented duration, if known.
type DurationSource interface {
	Duration() (time.Duration, bool)
}
