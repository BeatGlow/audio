package pcmformat

import (
	"math"
	"math/bits"
	"time"
)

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
