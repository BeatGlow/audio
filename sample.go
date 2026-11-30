package audio

import (
	"encoding/binary"
	"math"
	"reflect"
)

// Sample permits the numeric types used by raw sample-word I/O. PCM streams
// use int8, int16, int32, uint8, uint16, uint32, float32, or float64, including
// named forms. Integer samples are right-justified at the valid bit depth
// declared by [Encoding]. See [ValidateFormat].
type Sample interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64
}

// Samples represents a mono audio buffer, or a single channel.
type Samples[T Sample] []T

// Decode reads samples encoded in b using the specified byte order.
func (s Samples[T]) Decode(b []byte, order binary.ByteOrder) {
	sampleType := reflect.TypeFor[T]()
	kind, size := sampleType.Kind(), sampleType.Size()
	switch {
	case kind == reflect.Float32:
		for i := range s {
			s[i] = T(math.Float32frombits(order.Uint32(b[i<<2:])))
		}
	case kind == reflect.Float64:
		for i := range s {
			s[i] = T(math.Float64frombits(order.Uint64(b[i<<3:])))
		}
	case size == 1:
		for i, v := range b {
			s[i] = T(v)
		}
	case size == 2:
		for i := range s {
			s[i] = T(order.Uint16(b[i<<1:]))
		}
	case size == 4:
		for i := range s {
			s[i] = T(order.Uint32(b[i<<2:]))
		}
	case size == 8:
		for i := range s {
			s[i] = T(order.Uint64(b[i<<3:]))
		}
	}
}

// Encode writes the sample slice as bytes in b.
func (s Samples[T]) Encode(b []byte, order binary.ByteOrder) {
	sampleType := reflect.TypeFor[T]()
	kind, size := sampleType.Kind(), sampleType.Size()
	switch {
	case kind == reflect.Float32:
		for i, v := range s {
			order.PutUint32(b[i<<2:], math.Float32bits(float32(v)))
		}
	case kind == reflect.Float64:
		for i, v := range s {
			order.PutUint64(b[i<<3:], math.Float64bits(float64(v)))
		}
	case size == 1:
		for i, v := range s {
			b[i] = byte(v)
		}
	case size == 2:
		for i, v := range s {
			order.PutUint16(b[i<<1:], uint16(v))
		}
	case size == 4:
		for i, v := range s {
			order.PutUint32(b[i<<2:], uint32(v))
		}
	case size == 8:
		for i, v := range s {
			order.PutUint64(b[i<<3:], uint64(v))
		}
	}
}

// intSize is the number of bits used by int, uint, and uintptr.
const intSize = 32 << (^uint(0) >> 63)

// BitsPerSample is the number of bits required to store one sample.
func (s Samples[T]) BitsPerSample() int {
	return int(reflect.TypeFor[T]().Size()) * 8
}

// Deinterleave splits complete interleaved frames into channel planes.
//
// Pass nil dst to allocate, or supply at least channels planes with room
// for all frames. The source and destination must use separate storage.
// Invalid channel counts, partial frames, and short destinations return
// nil before writing any samples.
func Deinterleave[T Sample](dst Buffer[T], src Samples[T], channels int) Buffer[T] {
	if channels <= 0 || len(src)%channels != 0 {
		return nil
	}

	samples := len(src) / channels

	if dst == nil {
		dst = make(Buffer[T], channels)
		for i := range channels {
			dst[i] = make(Samples[T], samples)
		}
	} else {
		if len(dst) < channels {
			return nil
		}
		for _, plane := range dst[:channels] {
			if len(plane) < samples {
				return nil
			}
		}
	}

	if channels == 1 {
		copy(dst[0], src)
	} else {
		for i, sample := range src {
			dst[i%channels][i/channels] = sample
		}
	}

	return dst
}

// Interleave copies equal-length channel planes into one interleaved slice.
//
// Pass nil dst to allocate, or supply room for all samples. The source and
// destination must use separate storage. Unequal planes and short
// destinations return nil before writing any samples.
func Interleave[T Sample](dst Samples[T], src Buffer[T]) Samples[T] {
	if len(src) == 0 {
		return dst
	}

	channels := len(src)
	samples := len(src[0])
	if samples > math.MaxInt/channels || !validPlanes(src, channels, samples) {
		return nil
	}
	total := channels * samples

	if dst == nil {
		dst = make(Samples[T], total)
	} else if len(dst) < total {
		return nil
	}

	for i := range samples {
		o := i * channels
		for c := range channels {
			dst[o+c] = src[c][i]
		}
	}

	return dst
}
