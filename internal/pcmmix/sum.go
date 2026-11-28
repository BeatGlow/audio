// Package pcmmix accumulates and clips planar PCM blocks.
package pcmmix

import (
	"math"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

// Sum holds one reusable mix block in the negotiated encoding.
type Sum[T pcmformat.Sample] struct {
	frames                       int
	floats                       []float64
	ints                         []int64
	midpoint, minValue, maxValue int64
}

// New allocates accumulation space for a validated PCM format and block size.
func New[T pcmformat.Sample](format pcmformat.Format, frames int) Sum[T] {
	s := Sum[T]{frames: frames}
	size := len(format.Layout) * frames
	if format.Encoding.Kind == pcmformat.FloatPCM {
		s.floats = make([]float64, size)
	} else {
		s.ints = make([]int64, size)
		half := int64(1) << (format.Encoding.Bits - 1)
		s.minValue, s.maxValue = -half, half-1
		if format.Encoding.Kind == pcmformat.UnsignedPCM {
			s.midpoint = half
		}
	}
	return s
}

// Reset starts a silent block.
func (s *Sum[T]) Reset() {
	clear(s.floats)
	clear(s.ints)
}

// Add sums the first frames of an input block.
func (s *Sum[T]) Add(src [][]T, frames int) {
	if s.floats != nil {
		for ch, plane := range src {
			sum := s.floats[ch*s.frames:][:frames]
			for i, sample := range plane[:frames] {
				sum[i] += float64(sample)
			}
		}
		return
	}
	for ch, plane := range src {
		sum := s.ints[ch*s.frames:][:frames]
		for i, sample := range plane[:frames] {
			sum[i] += int64(sample) - s.midpoint
		}
	}
}

// Scale attenuates the first frames of each accumulated plane before clipping.
// The caller provides a gain between zero and one.
func (s *Sum[T]) Scale(gain float64, frames int) {
	if s.floats != nil {
		for start := 0; start < len(s.floats); start += s.frames {
			plane := s.floats[start : start+frames]
			for i := range plane {
				plane[i] *= gain
			}
		}
		return
	}
	for start := 0; start < len(s.ints); start += s.frames {
		plane := s.ints[start : start+frames]
		for i := range plane {
			plane[i] = int64(math.Round(float64(plane[i]) * gain))
		}
	}
}

// WrapWAVAccumulator applies the Impulse Tracker WAV mixer's signed 32-bit
// wrap. The driver shifts the sum right by 14 before clipping to signed 16-bit
// PCM, so the normalized accumulator spans [-4, 4).
func (s *Sum[T]) WrapWAVAccumulator(frames int) {
	if s.floats != nil {
		for start := 0; start < len(s.floats); start += s.frames {
			plane := s.floats[start : start+frames]
			for i, value := range plane {
				if value < -4 || value >= 4 {
					plane[i] = value - 8*math.Floor((value+4)/8)
				}
			}
		}
		return
	}
	limit := -4 * s.minValue
	for start := 0; start < len(s.ints); start += s.frames {
		plane := s.ints[start : start+frames]
		for i, value := range plane {
			plane[i] = ((value + limit) & (2*limit - 1)) - limit
		}
	}
}

// Render clips the accumulated block into the first frames of dst.
func (s *Sum[T]) Render(dst [][]T, frames int) {
	if s.floats != nil {
		for ch, plane := range dst {
			sum := s.floats[ch*s.frames:][:frames]
			for i, value := range sum {
				if math.IsNaN(value) {
					value = 0
				}
				plane[i] = T(max(-1, min(1, value)))
			}
		}
		return
	}
	for ch, plane := range dst {
		sum := s.ints[ch*s.frames:][:frames]
		for i, value := range sum {
			plane[i] = T(max(s.minValue, min(s.maxValue, value)) + s.midpoint)
		}
	}
}

// AddNormalized adds a linear PCM sample to the mix before clipping.
func (s *Sum[T]) AddNormalized(channel, frame int, value float64) {
	index := channel*s.frames + frame
	if s.floats != nil {
		s.floats[index] += value
	} else {
		s.ints[index] += int64(math.Round(value * float64(-s.minValue)))
	}
}

// TrackerClickDecay approximates the WAV driver's integer click-removal decay.
const TrackerClickDecay = 4095.0 / 4096
