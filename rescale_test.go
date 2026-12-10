package audio_test

import (
	"math"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

// Sample-accurate seeking and duration math break when value*num overflows
// 64 bits or a rounding rule drifts, so the cases below cover products above
// 2^64, exact halves and each way a result can fail to fit.
func TestRescaleInt64(t *testing.T) {
	const max = math.MaxInt64
	tests := []struct {
		name     string
		value    int64
		num, den uint64
		mode     audio.Rounding
		want     int64
		ok       bool
	}{
		{"exact", 6, 3, 2, audio.RoundDown, 9, true},
		{"down truncates", 7, 1, 2, audio.RoundDown, 3, true},
		{"up rounds a remainder", 7, 1, 2, audio.RoundUp, 4, true},
		{"up keeps an exact quotient", 8, 1, 2, audio.RoundUp, 4, true},
		{"nearest rounds a half up", 5, 1, 2, audio.RoundNearest, 3, true},
		{"nearest rounds below half down", 7, 1, 3, audio.RoundNearest, 2, true},
		{"nearest with odd denominator", 4, 1, 3, audio.RoundNearest, 1, true},
		{"negative nearest rounds half away from zero", -5, 1, 2, audio.RoundNearest, -3, true},
		{"negative down moves toward zero", -7, 1, 2, audio.RoundDown, -3, true},
		{"negative up moves away from zero", -7, 1, 2, audio.RoundUp, -4, true},
		{"zero value", 0, 5, 3, audio.RoundUp, 0, true},
		{"zero numerator", 9, 0, 3, audio.RoundUp, 0, true},
		{"zero denominator", 9, 3, 0, audio.RoundDown, 0, false},
		// 2^62 * 2^40 does not fit in 64 bits, but dividing by 2^40 does.
		{"product above 64 bits", 1 << 62, 1 << 40, 1 << 40, audio.RoundDown, 1 << 62, true},
		{"max fits exactly", max, 1, 1, audio.RoundDown, max, true},
		{"max with equal numerator and denominator", max, 2, 2, audio.RoundUp, max, true},
		{"quotient above int64", max, 3, 2, audio.RoundDown, 0, false},
		{"up rounds an odd maximum", max, 1, 2, audio.RoundUp, max/2 + 1, true},
		{"quotient slightly above max", max, max, max - 1, audio.RoundUp, 0, false},
		{"nearest carry into the high word", max, math.MaxUint64, math.MaxUint64, audio.RoundNearest, max, true},
		{"quotient needs more than 64 bits", max, math.MaxUint64, 1, audio.RoundDown, 0, false},
		{"negative overflow", -max, 3, 2, audio.RoundDown, 0, false},
		{"negative minimum has no magnitude", math.MinInt64, 1, 1, audio.RoundDown, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := audio.Rescale(tt.value, tt.num, tt.den, tt.mode)
			if ok != tt.ok || ok && got != tt.want {
				t.Fatalf("Rescale(%d, %d, %d) = %d, %v; want %d, %v", tt.value, tt.num, tt.den, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// MP4 and M4A durations run on unsigned tick counts that exceed int64, so
// the unsigned form must keep the whole range.
func TestRescaleUint64(t *testing.T) {
	got, ok := audio.Rescale(uint64(math.MaxUint64), 1, 2, audio.RoundNearest)
	if !ok || got != 1<<63 {
		t.Fatalf("got %d, %v; want 2^63", got, ok)
	}
	if _, ok := audio.Rescale(uint64(math.MaxUint64), 2, 1, audio.RoundDown); ok {
		t.Fatal("a result above uint64 reported ok")
	}
	if _, ok := audio.Rescale(uint64(math.MaxUint64), 1, 1, audio.RoundUp); !ok {
		t.Fatal("an exact uint64 maximum with RoundUp failed")
	}
}

// A time reported for a frame must seek back to the same frame, at the
// largest durations the types allow.
func TestFrameTimeRoundTrip(t *testing.T) {
	for _, rate := range []int{8000, 44100, 48000, 96000, 11289600} {
		for _, frame := range []int64{0, 1, 12345, 1 << 33, 1 << 40} {
			at, ok := audio.TimeAtFrame(frame, rate)
			if !ok {
				t.Fatalf("TimeAtFrame(%d, %d) failed", frame, rate)
			}
			got, ok := audio.FrameAt(at, rate)
			if !ok || got != frame {
				t.Fatalf("rate %d: frame %d -> %v -> %d, %v", rate, frame, at, got, ok)
			}
		}
	}
	if _, ok := audio.TimeAtFrame(math.MaxInt64, 1); ok {
		t.Fatal("a frame whose time exceeds time.Duration reported ok")
	}
	if got, ok := audio.FrameAt(time.Duration(math.MaxInt64), 48000); !ok || got <= 0 {
		t.Fatalf("FrameAt(max) = %d, %v", got, ok)
	}
}
