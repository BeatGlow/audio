package dsp

import (
	"math"
	"reflect"
)

// MixBuffer holds one reusable mix block in the negotiated encoding.
type MixBuffer[T sample] struct {
	frames                       int
	floats                       []float64
	ints                         []int64
	midpoint, minValue, maxValue int64
}

// NewMixBuffer allocates accumulation space for one planar PCM block.
// The caller supplies positive dimensions and a valid sample depth for T.
func NewMixBuffer[T sample](channels, frames, sampleBits int) MixBuffer[T] {
	s := MixBuffer[T]{frames: frames}
	size := channels * frames
	kind := reflect.TypeFor[T]().Kind()
	if kind == reflect.Float32 || kind == reflect.Float64 {
		s.floats = make([]float64, size)
	} else {
		s.ints = make([]int64, size)
		half := int64(1) << (sampleBits - 1)
		s.minValue, s.maxValue = -half, half-1
		if kind >= reflect.Uint && kind <= reflect.Uintptr {
			s.midpoint = half
		}
	}
	return s
}

// Reset starts a silent block.
func (s *MixBuffer[T]) Reset() {
	clear(s.floats)
	clear(s.ints)
}

// Add sums the first frames of an input block. The block must fit the mix.
func (s *MixBuffer[T]) Add(src [][]T, frames int) {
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
func (s *MixBuffer[T]) Scale(gain float64, frames int) {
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

// Render clips the accumulated block into dst, which must fit the mix.
func (s *MixBuffer[T]) Render(dst [][]T, frames int) {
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
