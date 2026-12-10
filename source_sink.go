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

// Rounding selects how Rescale rounds an inexact quotient. It acts on the
// magnitude of the result, so a negative value rounds symmetrically.
type Rounding int

const (
	// RoundDown rounds toward zero.
	RoundDown Rounding = iota
	// RoundNearest rounds to the nearest integer and halves away from zero.
	RoundNearest
	// RoundUp rounds away from zero.
	RoundUp
)

// Rescale returns value*num/den computed in 128-bit arithmetic, rounded as
// mode says. It reports false when den is zero or the result does not fit T;
// for int64 the result magnitude is at most [math.MaxInt64]. A value or num
// of zero gives zero.
func Rescale[T int64 | uint64](value T, num, den uint64, mode Rounding) (T, bool) {
	if den == 0 {
		return 0, false
	}
	var zero T
	signed := zero-1 < zero
	neg := value < 0
	magnitude := uint64(value)
	if neg {
		magnitude = -magnitude
	}
	limit := uint64(math.MaxUint64)
	if signed {
		limit = math.MaxInt64
	}
	hi, lo := bits.Mul64(magnitude, num)
	if mode == RoundNearest {
		var carry uint64
		lo, carry = bits.Add64(lo, den/2, 0)
		hi += carry
	}
	if hi >= den {
		return 0, false
	}
	q, rest := bits.Div64(hi, lo, den)
	if mode == RoundUp && rest != 0 {
		if q == math.MaxUint64 {
			return 0, false
		}
		q++
	}
	if q > limit {
		return 0, false
	}
	if neg {
		return -T(q), true
	}
	return T(q), true
}

// FrameAt returns the frame at or immediately before an elapsed time.
func FrameAt(at time.Duration, rate int) (int64, bool) {
	if at < 0 || rate <= 0 {
		return 0, false
	}
	return Rescale(int64(at), uint64(rate), uint64(time.Second), RoundDown)
}

// TimeAtFrame reports the first nanosecond at or after the frame's start. This
// rounding lets the reported time seek back to the same frame at audio rates.
func TimeAtFrame(frame int64, rate int) (time.Duration, bool) {
	if frame < 0 || rate <= 0 {
		return 0, false
	}
	ns, ok := Rescale(frame, uint64(time.Second), uint64(rate), RoundUp)
	return time.Duration(ns), ok
}

// FrameCounter reports the presentation frame count at the output sample rate.
// The boolean is false when the count is unknown.
type FrameCounter interface {
	FrameCount() (int64, bool)
}

// FrameSeeker seeks to an exact, zero-based frame in the output timeline.
// If the frame count is known, seeking to it positions the source at EOF.
// Use [FrameAt] to convert a time to a frame number.
type FrameSeeker interface {
	SeekFrame(int64) error
}
