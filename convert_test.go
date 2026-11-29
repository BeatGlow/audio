package audio_test

import (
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
