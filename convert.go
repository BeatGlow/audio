package audio

import (
	"math"
	"reflect"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

const int16ToFloat = math.MaxInt16 + 1

// ToInt16 converts samples in s to signed 16-bit PCM in dst. The midpoint of
// unsigned PCM is treated as silence. Floating-point samples are rounded to the
// nearest PCM value and clipped to the int16 range. NaN becomes silence.
//
// The provided buffer dst should be nil, or adequately sized to fit all samples.
func (s Samples[T]) ToInt16(dst []int16) []int16 {
	if dst == nil {
		dst = make([]int16, len(s))
	}

	const signBit = 1 << 15
	switch reflect.TypeFor[T]().Kind() {
	case reflect.Int:
		for i, v := range s {
			dst[i] = int16(int(v) >> (intSize - 16))
		}
	case reflect.Int8:
		for i, v := range s {
			dst[i] = int16(v) << 8
		}
	case reflect.Int16:
		for i, v := range s {
			dst[i] = int16(v)
		}
	case reflect.Int32:
		for i, v := range s {
			dst[i] = int16(int32(v) >> 16)
		}
	case reflect.Int64:
		for i, v := range s {
			dst[i] = int16(int64(v) >> 48)
		}
	case reflect.Uint, reflect.Uintptr:
		for i, v := range s {
			dst[i] = int16(uint(v)>>(intSize-16) ^ signBit)
		}
	case reflect.Uint8:
		for i, v := range s {
			dst[i] = int16(uint16(v)<<8 ^ signBit)
		}
	case reflect.Uint16:
		for i, v := range s {
			dst[i] = int16(uint16(v) ^ signBit)
		}
	case reflect.Uint32:
		for i, v := range s {
			dst[i] = int16(uint32(v)>>16 ^ signBit)
		}
	case reflect.Uint64:
		for i, v := range s {
			dst[i] = int16(uint64(v)>>48 ^ signBit)
		}
	case reflect.Float32, reflect.Float64:
		for i, v := range s {
			scaled := math.Round(float64(v) * int16ToFloat)
			if math.IsNaN(scaled) {
				dst[i] = 0
				continue
			}
			dst[i] = int16(min(max(scaled, math.MinInt16), math.MaxInt16))
		}
	}

	return dst
}

// ToFloat converts samples in s to normalized float64 samples in dst.
// Pass a nil destination to allocate storage, or provide room for all samples.
func (s Samples[T]) ToFloat(dst []float64) []float64 {
	return pcmformat.NormalizeSamples(dst, s)
}

// ToComplex converts the samples in s to []complex128 in dst.
func (s Samples[T]) ToComplex(dst []complex128) []complex128 {
	if dst == nil {
		dst = make([]complex128, len(s))
	}

	midpoint, divisor := pcmformat.FloatSampleScale[T]()
	if divisor == 1 {
		for i, v := range s {
			dst[i] = complex(float64(v), 0)
		}
	} else {
		scale := 1 / divisor
		for i, v := range s {
			dst[i] = complex((float64(v)-midpoint)*scale, 0)
		}
	}
	return dst
}
