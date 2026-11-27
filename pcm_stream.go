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

// Sink consumes PCM channel planes. WriteFrames may accept a prefix and returns
// the number of frames accepted. The sink reads the planes only during the call.
type Sink[T Sample] interface {
	PCMFormat() PCMFormat
	WriteFrames(src Buffer[T]) (int, error)
}

// Mixer runs a fixed group of PCM sources into a sink.
type Mixer[T Sample] interface {
	PCMFormat() PCMFormat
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
