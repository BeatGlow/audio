package pcmformat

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

// FloatSampleScale returns the midpoint and divisor for normalizing integer
// PCM. A divisor of one identifies floating point samples.
func FloatSampleScale[T Sample]() (midpoint, divisor float64) {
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

	midpoint, divisor := FloatSampleScale[T]()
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
