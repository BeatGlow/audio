package audio_test

import (
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestConvertPCMToInt16(t *testing.T) {
	type signedPCM int32
	type unsignedPCM uint8
	type floatingPCM float32
	nativeMidpoint := uintptr(1) << (strconv.IntSize - 1)
	for _, tt := range []struct {
		name    string
		convert func([]int16) []int16
		want    []int16
	}{
		{
			"signed PCM retains its high bits",
			audio.Samples[int32]{-0x40000000, 0x12340000}.ToInt16,
			[]int16{-0x4000, 0x1234},
		},
		{
			"named signed PCM retains its high bits",
			audio.Samples[signedPCM]{-0x40000000, 0x12340000}.ToInt16,
			[]int16{-0x4000, 0x1234},
		},
		{
			"signed eight-bit PCM expands its full range",
			audio.Samples[int8]{-128, -1, 0, 127}.ToInt16,
			[]int16{-32768, -256, 0, 32512},
		},
		{
			"named unsigned PCM shifts silence to zero",
			audio.Samples[unsignedPCM]{0, 128, 255}.ToInt16,
			[]int16{-32768, 0, 32512},
		},
		{
			"unsigned sixteen-bit PCM shifts silence to zero",
			audio.Samples[uint16]{0, 1 << 15, 1<<16 - 1}.ToInt16,
			[]int16{-32768, 0, 32767},
		},
		{
			"unsigned wider PCM retains the high bits around silence",
			audio.Samples[uint32]{0, 1 << 31, 1<<32 - 1}.ToInt16,
			[]int16{-32768, 0, 32767},
		},
		{
			"unsigned native-width PCM retains the high bits around silence",
			audio.Samples[uintptr]{0, nativeMidpoint, ^uintptr(0)}.ToInt16,
			[]int16{-32768, 0, 32767},
		},
		{
			"named float PCM scales to sixteen bits",
			audio.Samples[floatingPCM]{-0.5, 0.5}.ToInt16,
			[]int16{-16384, 16384},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dst := append(slices.Repeat([]int16{99}, len(tt.want)), 42)
			want := append(slices.Clone(tt.want), 42)
			if got := tt.convert(dst); !slices.Equal(got, want) || !slices.Equal(dst, want) {
				t.Errorf("conversion returned %v and wrote %v, want %v", got, dst, want)
			}
		})
	}
}

func TestConvertFloatPCMToInt16RoundsAndSaturates(t *testing.T) {
	samples := audio.Samples[float64]{
		math.Inf(-1), -1.25, -1, -1.5 / 32768, -0.25 / 32768, math.NaN(),
		0.25 / 32768, 1.5 / 32768, 1, 1.25, math.Inf(1),
	}
	want := []int16{-32768, -32768, -32768, -2, 0, 0, 0, 2, 32767, 32767, 32767}
	if got := samples.ToInt16(nil); !slices.Equal(got, want) {
		t.Errorf("converted samples %v, want %v", got, want)
	}
}

func TestConvertFloatPreservesEachChannel(t *testing.T) {
	channels := audio.Buffer[int16]{{-32768, 0}, {16384}}
	want := [][]float64{{-1, 0}, {0.5}}
	got := channels.ToFloat(nil)
	if !slices.EqualFunc(got, want, slices.Equal[[]float64]) {
		t.Errorf("converted channels %v, want %v", got, want)
	}
}

func TestSamplesConvertRightJustifiedPCMAtEveryEvenDepth(t *testing.T) {
	for _, tt := range []struct {
		bits int
		peak int16
	}{
		{bits: 8, peak: 32512},
		{bits: 10, peak: 32704},
		{bits: 12, peak: 32752},
		{bits: 14, peak: 32764},
		{bits: 16, peak: 32767},
		{bits: 18, peak: 32767},
		{bits: 20, peak: 32767},
		{bits: 22, peak: 32767},
		{bits: 24, peak: 32767},
		{bits: 26, peak: 32767},
		{bits: 28, peak: 32767},
		{bits: 30, peak: 32767},
		{bits: 32, peak: 32767},
	} {
		t.Run(strconv.Itoa(tt.bits)+" bits", func(t *testing.T) {
			midpoint := int64(1) << (tt.bits - 1)
			peak := 1 - 1/float64(midpoint)
			t.Run("signed", func(t *testing.T) {
				encoding := audio.Encoding{Kind: audio.SignedPCM, Bits: tt.bits}
				samples := audio.Samples[int32]{int32(-midpoint), 0, int32(midpoint - 1)}
				assertSampleConversions(t, samples, encoding, peak, tt.peak)
			})
			t.Run("unsigned", func(t *testing.T) {
				encoding := audio.Encoding{Kind: audio.UnsignedPCM, Bits: tt.bits}
				samples := audio.Samples[uint32]{0, uint32(midpoint), uint32(2*midpoint - 1)}
				assertSampleConversions(t, samples, encoding, peak, tt.peak)
			})
		})
	}
}

func assertSampleConversions[T audio.Sample](
	t *testing.T, samples audio.Samples[T], encoding audio.Encoding, peak float64, peak16 int16,
) {
	t.Helper()

	wantFloat := []float64{-1, 0, peak, 42}
	dst := []float64{9, 9, 9, 42}
	gotFloat, err := samples.ToFloatWithEncoding(dst, encoding)
	if err != nil || !slices.Equal(gotFloat, wantFloat) || !slices.Equal(dst, wantFloat) {
		t.Errorf("float conversion = %v, %v, wrote %v, want %v", gotFloat, err, dst, wantFloat)
	}

	wantComplex := []complex128{-1, 0, complex(peak, 0)}
	gotComplex, err := samples.ToComplexWithEncoding(nil, encoding)
	if err != nil || !slices.Equal(gotComplex, wantComplex) {
		t.Errorf("complex conversion = %v, %v, want %v", gotComplex, err, wantComplex)
	}

	wantInt := []int16{-32768, 0, peak16}
	gotInt, err := samples.ToInt16WithEncoding(nil, encoding)
	if err != nil || !slices.Equal(gotInt, wantInt) {
		t.Errorf("int16 conversion = %v, %v, want %v", gotInt, err, wantInt)
	}

	step := int64(1) << (32 - encoding.Bits)
	wantInt32 := []int32{math.MinInt32, 0, int32(1<<31 - step)}
	gotInt32, err := samples.ToInt32WithEncoding(nil, encoding)
	if err != nil || !slices.Equal(gotInt32, wantInt32) {
		t.Errorf("int32 conversion = %v, %v, want %v", gotInt32, err, wantInt32)
	}
}

// Ties (here -2 and 2 of 18 bits, half a 16-bit code) round half away from
// zero: tag C, the user's choice of 2026-12-08.
func TestSamplesNarrowUsingValidBitsAndRoundTies(t *testing.T) {
	type sample18 int32
	samples := audio.Samples[sample18]{-131072, -2, -1, 0, 1, 2, 131071}
	encoding := audio.Encoding{Kind: audio.SignedPCM, Bits: 18}
	want := []int16{-32768, -1, 0, 0, 0, 1, 32767}
	if got, err := samples.ToInt16WithEncoding(nil, encoding); err != nil || !slices.Equal(got, want) {
		t.Errorf("int16 conversion = %v, %v, want %v", got, err, want)
	}
}

// halfLSB is an exact tie and rounds half away from zero (tag C, the user's
// choice of 2026-12-08).
func TestSamplesConvertFloatToInt32WithRoundingAndSaturation(t *testing.T) {
	const halfLSB = 0.5 / (1 << 31)
	samples := audio.Samples[float64]{
		math.Inf(-1), -1, -halfLSB, -halfLSB / 2, math.NaN(),
		halfLSB / 2, halfLSB, .5, 1, math.Inf(1),
	}
	encoding := audio.Encoding{Kind: audio.FloatPCM, Bits: 64}
	dst := make([]int32, len(samples)+1)
	dst[len(samples)] = 42
	want := []int32{math.MinInt32, math.MinInt32, -1, 0, 0, 0, 1, 1 << 30, math.MaxInt32, math.MaxInt32, 42}
	got, err := samples.ToInt32WithEncoding(dst, encoding)
	if err != nil || !slices.Equal(got, want) || !slices.Equal(dst, want) {
		t.Errorf("int32 conversion = %v, %v, wrote %v, want %v", got, err, dst, want)
	}
}

func TestSamplesRejectInvalidConversionBeforeWriting(t *testing.T) {
	samples := audio.Samples[int16]{-8, 8}
	for _, tt := range []struct {
		name     string
		encoding audio.Encoding
		dst      []float64
		wantErr  error
	}{
		{
			name:     "encoding exceeds storage width",
			encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 18},
			dst:      []float64{42, 42},
			wantErr:  audio.ErrFormat,
		},
		{
			name:     "unsigned encoding has signed storage",
			encoding: audio.Encoding{Kind: audio.UnsignedPCM, Bits: 16},
			dst:      []float64{42, 42},
			wantErr:  audio.ErrFormat,
		},
		{
			name:     "destination cannot hold all samples",
			encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
			dst:      []float64{42},
			wantErr:  io.ErrShortBuffer,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := slices.Clone(tt.dst)
			got, err := samples.ToFloatWithEncoding(tt.dst, tt.encoding)
			if got != nil || !errors.Is(err, tt.wantErr) || !slices.Equal(tt.dst, want) {
				t.Errorf("conversion = %v, %v, wrote %v, want %v and an untouched destination", got, err, tt.dst, tt.wantErr)
			}
		})
	}
}
