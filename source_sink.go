package audio

import (
	"context"
	"math"
	"math/bits"
	"time"
)

// Source generates PCM in caller-owned channel planes. ReadFrames returns the
// valid frame count, which may be positive with an error. The source may reuse
// its own state as soon as the read returns. Use the channel order in
// PCMFormat, and consume the returned prefix of each plane before handling
// the error. End of input is io.EOF, possibly with valid frames. Serialize
// calls unless the implementation documents concurrent use.
type Source[T Sample] interface {
	PCMFormat() Format
	ReadFrames(dst Buffer[T]) (int, error)
}

// ContextSource is a source whose pending reads can be interrupted by context
// cancellation. ReadFramesContext uses the same buffer and frame-count rules
// as Source.ReadFrames. A blocked read must return when ctx is canceled,
// without requiring the caller to close the source. A nil context returns
// [ErrNilContext] from library adapters.
type ContextSource[T Sample] interface {
	Source[T]
	ReadFramesContext(ctx context.Context, dst Buffer[T]) (int, error)
}

// Sink consumes PCM channel planes. WriteFrames may accept a prefix and returns
// the number of frames accepted. The sink reads the planes only during the call.
// Retry an unwritten suffix after a short write with a nil error.
type Sink[T Sample] interface {
	PCMFormat() Format
	WriteFrames(src Buffer[T]) (int, error)
}

// ContextSink is a sink whose pending writes can be interrupted by context
// cancellation. WriteFramesContext reports frames accepted before it stopped.
// Any accepted frames remain owned by the sink.
type ContextSink[T Sample] interface {
	Sink[T]
	WriteFramesContext(ctx context.Context, src Buffer[T]) (int, error)
}

// BlockSizeHint suggests a preferred PCM read or write size in frames.
type BlockSizeHint interface {
	PreferredBlockFrames() int
}

// DurationSource reports the presented duration, if known.
type DurationSource interface {
	Duration() (time.Duration, bool)
}

// FrameAt returns the frame at or immediately before an elapsed time.
func FrameAt(at time.Duration, rate int) (int64, bool) {
	if at < 0 || rate <= 0 {
		return 0, false
	}
	hi, lo := bits.Mul64(uint64(at), uint64(rate))
	if hi >= uint64(time.Second) {
		return 0, false
	}
	frame, _ := bits.Div64(hi, lo, uint64(time.Second))
	return int64(frame), frame <= math.MaxInt64
}

// TimeAtFrame reports the first nanosecond at or after the frame's start. This
// rounding lets the reported time seek back to the same frame at audio rates.
func TimeAtFrame(frame int64, rate int) (time.Duration, bool) {
	if frame < 0 || rate <= 0 {
		return 0, false
	}
	hi, lo := bits.Mul64(uint64(frame), uint64(time.Second))
	if hi >= uint64(rate) {
		return 0, false
	}
	ns, remainder := bits.Div64(hi, lo, uint64(rate))
	if ns > math.MaxInt64 || ns == math.MaxInt64 && remainder != 0 {
		return 0, false
	}
	if remainder != 0 {
		ns++
	}
	return time.Duration(ns), true
}
