package audio

import (
	"io"
	"math"
	"reflect"

	"github.com/BeatGlow/audio/dsp"
)

const int16ToFloat = math.MaxInt16 + 1

// ToInt16 converts samples in s to signed 16-bit PCM in dst. The midpoint of
// unsigned PCM is treated as silence. Floating-point samples are rounded to the
// nearest PCM value and clipped to the int16 range. NaN becomes silence.
// Integer samples use the storage width of T. For a declared valid bit depth,
// use [Samples.ToInt16WithEncoding].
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
			// Ties round half away from zero, as in roundPCM (tag C).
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
// Integer samples use the storage width of T. For a declared valid bit depth,
// use [Samples.ToFloatWithEncoding].
// Pass a nil destination to allocate storage, or provide room for all samples.
func (s Samples[T]) ToFloat(dst []float64) []float64 {
	return dsp.NormalizeSamples(dst, s)
}

// ToComplex converts the samples in s to []complex128 in dst.
// Integer samples use the storage width of T. For a declared valid bit depth,
// use [Samples.ToComplexWithEncoding].
func (s Samples[T]) ToComplex(dst []complex128) []complex128 {
	return dsp.NormalizeComplexSamples(dst, s)
}

// ToInt16WithEncoding converts samples in s from encoding to signed 16-bit PCM.
// Integer samples are right-justified. Unsigned samples are centered at their
// midpoint. Results round to nearest with ties away from zero, saturate to the
// int16 range, and represent NaN as silence.
//
// Pass nil dst to allocate or provide room for all samples. An incompatible
// encoding returns [ErrFormat] and a short dst returns [io.ErrShortBuffer].
func (s Samples[T]) ToInt16WithEncoding(dst []int16, encoding Encoding) ([]int16, error) {
	dst, err := prepareSampleConversion[T](dst, len(s), encoding)
	if err != nil {
		return nil, err
	}
	copyPCM[int16, T](dst, s, newPCMConversion(encoding, Encoding{Kind: SignedPCM, Bits: 16}))
	return dst, nil
}

// ToInt32WithEncoding converts samples in s from encoding to signed 32-bit PCM.
// It scales right-justified integer samples from their valid bit depth and
// centers unsigned PCM at its midpoint. Results round to nearest with ties
// away from zero, saturate to the int32 range, and represent NaN as silence.
//
// Pass nil dst to allocate or provide room for all samples. An incompatible
// encoding returns [ErrFormat] and a short dst returns [io.ErrShortBuffer].
func (s Samples[T]) ToInt32WithEncoding(dst []int32, encoding Encoding) ([]int32, error) {
	dst, err := prepareSampleConversion[T](dst, len(s), encoding)
	if err != nil {
		return nil, err
	}
	copyPCM[int32, T](dst, s, newPCMConversion(encoding, Encoding{Kind: SignedPCM, Bits: 32}))
	return dst, nil
}

// ToFloatWithEncoding converts samples in s from encoding to normalized float64
// samples. Right-justified integer PCM is centered at silence and scaled by
// 2^(1 - encoding.Bits). Floating-point samples retain their values.
//
// Pass nil dst to allocate or provide room for all samples. An incompatible
// encoding returns [ErrFormat] and a short dst returns [io.ErrShortBuffer].
func (s Samples[T]) ToFloatWithEncoding(dst []float64, encoding Encoding) ([]float64, error) {
	dst, err := prepareSampleConversion[T](dst, len(s), encoding)
	if err != nil {
		return nil, err
	}
	copyPCM[float64, T](dst, s, newPCMConversion(encoding, Encoding{Kind: FloatPCM, Bits: 64}))
	return dst, nil
}

// ToComplexWithEncoding writes the values from [Samples.ToFloatWithEncoding]
// to the real parts of dst and sets their imaginary parts to zero.
//
// Pass nil dst to allocate or provide room for all samples. An incompatible
// encoding returns [ErrFormat] and a short dst returns [io.ErrShortBuffer].
func (s Samples[T]) ToComplexWithEncoding(dst []complex128, encoding Encoding) ([]complex128, error) {
	dst, err := prepareSampleConversion[T](dst, len(s), encoding)
	if err != nil {
		return nil, err
	}
	if encoding.Kind == FloatPCM {
		return s.ToComplex(dst), nil
	}
	conversion := newPCMConversion(encoding, Encoding{Kind: FloatPCM, Bits: 64})
	for i, sample := range s {
		dst[i] = complex(conversion.scaleSample(float64(sample)), 0)
	}
	return dst, nil
}

func prepareSampleConversion[From Sample, To any](dst []To, count int, encoding Encoding) ([]To, error) {
	if err := validateEncoding[From](encoding); err != nil {
		return nil, err
	}
	if dst == nil {
		return make([]To, count), nil
	}
	if len(dst) < count {
		return nil, io.ErrShortBuffer
	}
	return dst, nil
}
