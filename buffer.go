package audio

import (
	"math"
	"reflect"

	"github.com/BeatGlow/audio/dsp"
)

// Buffer represents a multi channel audio buffer.
type Buffer[T Sample] [][]T

// BufferFor returns planes sized for one block of sink: one plane per channel
// of its layout, PreferredBlockFrames frames when it implements
// [BlockSizeHint] and 256 otherwise. The planes share one allocation. A sink
// with no channels returns nil.
func BufferFor[T Sample](sink Sink[T]) Buffer[T] {
	if sink == nil {
		return nil
	}
	channels := len(sink.PCMFormat().Layout)
	if channels == 0 {
		return nil
	}
	frames := defaultBlockFrames
	if hint, ok := sink.(BlockSizeHint); ok {
		if preferred := hint.PreferredBlockFrames(); preferred > 0 {
			frames = preferred
		}
	}
	if frames > math.MaxInt/channels {
		return nil
	}
	return NewBuffer[T](channels, frames)
}

// NewBuffer returns zeroed planes of frames samples for each of channels. The
// planes share one allocation, and each plane's capacity ends at its own
// length, so appending to one plane never overwrites its neighbor. It returns
// nil when channels is not positive, frames is negative or the sample count
// overflows int.
func NewBuffer[T Sample](channels, frames int) Buffer[T] {
	if channels <= 0 || frames < 0 || frames > math.MaxInt/channels {
		return nil
	}
	planes := make(Buffer[T], channels)
	storage := make([]T, channels*frames)
	for ch := range planes {
		planes[ch] = storage[ch*frames : (ch+1)*frames : (ch+1)*frames]
	}
	return planes
}

// Channels is the number of channels in the buffer.
func (b Buffer[T]) Channels() int {
	return len(b)
}

// Frames reports the number of complete frames across all planes.
func (b Buffer[T]) Frames() int {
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
		dst[i] = dsp.NormalizeSamples(dst[i], b[i])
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

	var samples = b.Frames()
	for sample := range samples {
		var total float64
		for channel := range channels {
			total += float64(b[channel][sample])
		}
		dst[sample] = T(total / float64(channels))
	}

	return samples
}
