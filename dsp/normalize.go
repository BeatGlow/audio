package dsp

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

// NormalizeSamples converts src to normalized float64 samples in dst.
//
// The provided buffer dst should be nil, or adequately sized to fit all samples.
func NormalizeSamples[T Sample](dst []float64, s []T) []float64 {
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

// NormalizeComplexSamples writes normalized samples to the real part of dst.
// A nil destination allocates storage. Otherwise it must fit all samples.
func NormalizeComplexSamples[T Sample](dst []complex128, src []T) []complex128 {
	if dst == nil {
		dst = make([]complex128, len(src))
	}
	midpoint, divisor := floatSampleScale[T]()
	if divisor == 1 {
		for i, v := range src {
			dst[i] = complex(float64(v), 0)
		}
	} else {
		scale := 1 / divisor
		for i, v := range src {
			dst[i] = complex((float64(v)-midpoint)*scale, 0)
		}
	}
	return dst
}

// Sample is the constraint for the element type of PCM sample slices. It
// permits Go integer and floating-point types and their named forms.
type Sample interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64
}
