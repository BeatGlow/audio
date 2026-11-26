package audio

import (
	"math"
	"reflect"
)

const (
	intToFloat   = math.MaxInt + 1
	int8ToFloat  = math.MaxInt8 + 1
	int16ToFloat = math.MaxInt16 + 1
	int32ToFloat = math.MaxInt32 + 1
	int64ToFloat = math.MaxInt64 + 1
)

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

// floatSampleScale returns the midpoint and divisor for normalizing integer
// PCM. A divisor of one identifies floating point samples.
func floatSampleScale[T Sample]() (midpoint, divisor float64) {
	switch reflect.TypeFor[T]().Kind() {
	case reflect.Int8:
		return 0, int8ToFloat
	case reflect.Int16:
		return 0, int16ToFloat
	case reflect.Int32:
		return 0, int32ToFloat
	case reflect.Int64:
		return 0, int64ToFloat
	case reflect.Int:
		return 0, intToFloat
	case reflect.Uint8:
		return int8ToFloat, int8ToFloat
	case reflect.Uint16:
		return int16ToFloat, int16ToFloat
	case reflect.Uint32:
		return int32ToFloat, int32ToFloat
	case reflect.Uint64:
		return int64ToFloat, int64ToFloat
	case reflect.Uint, reflect.Uintptr:
		return intToFloat, intToFloat
	default:
		return 0, 1
	}
}

// ToFloat converts samples in s to []float64 in dst.
//
// The provided buffer dst should be nil, or adequately sized to fit all samples.
func (s Samples[T]) ToFloat(dst []float64) []float64 {
	if dst == nil {
		dst = make([]float64, len(s))
	}

	midpoint, divisor := floatSampleScale[T]()
	if divisor == 1 {
		for i, v := range s {
			dst[i] = float64(v)
		}
	} else {
		scale := 1 / divisor
		for i, v := range s {
			dst[i] = (float64(v) - midpoint) * scale
		}
	}
	return dst
}

// ToComplex converts the samples in s to []complex128 in dst.
func (s Samples[T]) ToComplex(dst []complex128) []complex128 {
	if dst == nil {
		dst = make([]complex128, len(s))
	}

	midpoint, divisor := floatSampleScale[T]()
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

// ToFloat converts the buffers in b to [][]float64 in dst.
//
// The provided buffer dst should be nil, or adequately sized to fit all samples in all channels.
func (b Buffer[T]) ToFloat(dst [][]float64) [][]float64 {
	if dst == nil {
		dst = make(Buffer[float64], len(b))
	}

	for i := range b {
		dst[i] = Samples[T](b[i]).ToFloat(dst[i])
	}

	return dst
}

// ToMono converts a multi channel buffer to a mono channel by averaging the sounds per channel.
func (b Buffer[T]) ToMono(dst Samples[T]) int {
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
