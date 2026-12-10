package dsp

import (
	"math"
	"reflect"
)

// MixBuffer holds one reusable mix block in the negotiated encoding. Its type
// parameter is any [Sample] type.
type MixBuffer[T Sample] struct {
	frames                       int
	floats                       []float64
	ints                         []int64
	midpoint, minValue, maxValue int64
}

// NewMixBuffer allocates accumulation space for one planar PCM block.
// The caller supplies positive dimensions and a valid sample depth for T.
func NewMixBuffer[T Sample](channels, frames, sampleBits int) MixBuffer[T] {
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

// Wrap folds the first frames of each accumulated plane into [-limit, limit)
// in normalized PCM units. The caller supplies a positive power of two.
//
// Wrap emulates the integer overflow of a tracker WAV driver's mix
// accumulator. Other callers want [MixBuffer.Render], which clips.
func (s *MixBuffer[T]) Wrap(limit, frames int) {
	if s.floats != nil {
		magnitude := float64(limit)
		width := 2 * magnitude
		for start := 0; start < len(s.floats); start += s.frames {
			plane := s.floats[start : start+frames]
			for i, value := range plane {
				if value < -magnitude || value >= magnitude {
					plane[i] = value - width*math.Floor((value+magnitude)/width)
				}
			}
		}
		return
	}
	if s.minValue == 0 || int64(limit) > math.MaxInt64/-s.minValue {
		return
	}
	magnitude := int64(limit) * -s.minValue
	for start := 0; start < len(s.ints); start += s.frames {
		plane := s.ints[start : start+frames]
		for i, value := range plane {
			plane[i] = ((value + magnitude) & (2*magnitude - 1)) - magnitude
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

// AddNormalized adds a linear PCM sample to the mix before clipping. The
// value is in normalized units, where 1 is full scale.
//
// AddNormalized emulates a tracker WAV driver mixing one sample at a time,
// rounding to its integer accumulator. Bulk callers want [MixBuffer.Add].
func (s *MixBuffer[T]) AddNormalized(channel, frame int, value float64) {
	index := channel*s.frames + frame
	if s.floats != nil {
		s.floats[index] += value
	} else {
		s.ints[index] += int64(math.Round(value * float64(-s.minValue)))
	}
}
