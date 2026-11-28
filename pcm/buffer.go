package pcm

import (
	"reflect"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

// Sample permits Go integer and floating-point types and their named forms.
type Sample interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64
}

// Buffer represents a multi channel audio buffer.
type Buffer[T Sample] [][]T

// Channels is the number of channels in the buffer.
func (b Buffer[T]) Channels() int {
	return len(b)
}

// Samples is the number of samples per channel.
func (b Buffer[T]) Samples() int {
	if len(b) == 0 {
		return 0
	}

	min := len(b[0])
	for _, samples := range b[1:] {
		if l := len(samples); l < min {
			min = l
		}
	}
	return min
}

// BitsPerSample is the number of bits required to store one sample.
func (b Buffer[T]) BitsPerSample() int {
	return int(reflect.TypeFor[T]().Size()) * 8
}

// ToFloat converts the buffers in b to [][]float64 in dst.
//
// The provided buffer dst should be nil, or adequately sized to fit all samples in all channels.
func (b Buffer[T]) ToFloat(dst [][]float64) [][]float64 {
	if dst == nil {
		dst = make(Buffer[float64], len(b))
	}

	for i := range b {
		dst[i] = pcmformat.NormalizeSamples(dst[i], b[i])
	}

	return dst
}

// ToMono converts a multi channel buffer to a mono channel by averaging the sounds per channel.
func (b Buffer[T]) ToMono(dst []T) int {
	var channels = b.Channels()
	if channels == 1 {
		// Fast path, only a single channel.
		return copy(dst, b[0])
	}

	var samples = b.Samples()
	for sample := range samples {
		var total float64
		for channel := range channels {
			total += float64(b[channel][sample])
		}
		dst[sample] = T(total / float64(channels))
	}

	return samples
}
