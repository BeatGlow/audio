package dsp_test

import (
	"math"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/dsp"
)

// Summing two loud signed inputs must clip at the sample range rather than
// wrap; wrapping would be audible as a loud click on every overload.
func TestMixBufferSignedIntegerClipsInsteadOfWrapping(t *testing.T) {
	mix := dsp.NewMixBuffer[int16](1, 4, 16)
	mix.Add([][]int16{{20000, -20000, 100, 0}}, 4)
	mix.Add([][]int16{{20000, -20000, -50, 0}}, 4)
	out := [][]int16{make([]int16, 4)}
	mix.Render(out, 4)
	if want := []int16{math.MaxInt16, math.MinInt16, 50, 0}; !reflect.DeepEqual(out[0], want) {
		t.Fatalf("rendered %v, want %v", out[0], want)
	}
}

// Unsigned PCM is centered on its midpoint, so silence must stay silence
// and two opposite offsets must cancel.
func TestMixBufferUnsignedKeepsMidpointSilence(t *testing.T) {
	mix := dsp.NewMixBuffer[uint8](1, 3, 8)
	mix.Add([][]uint8{{128, 138, 255}}, 3)
	mix.Add([][]uint8{{128, 118, 255}}, 3)
	out := [][]uint8{make([]uint8, 3)}
	mix.Render(out, 3)
	if want := []uint8{128, 128, 255}; !reflect.DeepEqual(out[0], want) {
		t.Fatalf("rendered %v, want %v", out[0], want)
	}
}

// Float mixes clip to [-1, 1] and a NaN input must come out as silence
// instead of poisoning the output stream.
func TestMixBufferFloatClipsAndScrubsNaN(t *testing.T) {
	mix := dsp.NewMixBuffer[float32](1, 4, 32)
	mix.Add([][]float32{{0.75, -2, float32(math.NaN()), 0.25}}, 4)
	mix.Add([][]float32{{0.75, 0, 0, 0}}, 4)
	out := [][]float32{make([]float32, 4)}
	mix.Render(out, 4)
	if want := []float32{1, -1, 0, 0.25}; !reflect.DeepEqual(out[0], want) {
		t.Fatalf("rendered %v, want %v", out[0], want)
	}
}

// Reset must return to silence, and Scale must attenuate the accumulated mix
// (used to avoid clipping when many voices play).
func TestMixBufferResetAndScale(t *testing.T) {
	mix := dsp.NewMixBuffer[int16](2, 2, 16)
	mix.Add([][]int16{{1000, 2000}, {-1000, -2000}}, 2)
	mix.Scale(0.5, 2)
	out := [][]int16{make([]int16, 2), make([]int16, 2)}
	mix.Render(out, 2)
	if want := [][]int16{{500, 1000}, {-500, -1000}}; !reflect.DeepEqual(out, want) {
		t.Fatalf("scaled %v, want %v", out, want)
	}
	mix.Reset()
	mix.Render(out, 2)
	if want := [][]int16{{0, 0}, {0, 0}}; !reflect.DeepEqual(out, want) {
		t.Fatalf("after Reset %v, want silence", out)
	}
}

// AddNormalized takes full-scale-relative values; a half-scale value must
// land at half of the integer range and at 0.5 in a float mix.
func TestMixBufferAddNormalized(t *testing.T) {
	ints := dsp.NewMixBuffer[int16](1, 1, 16)
	ints.AddNormalized(0, 0, 0.5)
	gotInt := [][]int16{make([]int16, 1)}
	ints.Render(gotInt, 1)
	if gotInt[0][0] != 16384 {
		t.Errorf("int16 = %d, want 16384", gotInt[0][0])
	}
	floats := dsp.NewMixBuffer[float64](1, 1, 64)
	floats.AddNormalized(0, 0, 0.5)
	gotFloat := [][]float64{make([]float64, 1)}
	floats.Render(gotFloat, 1)
	if gotFloat[0][0] != 0.5 {
		t.Errorf("float64 = %v, want 0.5", gotFloat[0][0])
	}
}

// Wrap folds an overloaded integer mix like two's-complement hardware does,
// so a +1.5x full-scale peak reappears at -0.5x rather than clipping.
func TestMixBufferWrapFoldsOverload(t *testing.T) {
	mix := dsp.NewMixBuffer[int16](1, 2, 16)
	mix.Add([][]int16{{30000, -30000}}, 2)
	mix.Add([][]int16{{15000, -15000}}, 2)
	mix.Wrap(1, 2)
	out := [][]int16{make([]int16, 2)}
	mix.Render(out, 2)
	if want := []int16{45000 - 65536, 65536 - 45000}; !reflect.DeepEqual(out[0], want) {
		t.Fatalf("wrapped %v, want %v", out[0], want)
	}
}

// SQNR is quoted to users as roughly 6.02 dB per bit.
func TestSQNR(t *testing.T) {
	for bits, want := range map[int]float64{16: 96.33, 24: 144.49} {
		if got := dsp.SQNR(bits); math.Abs(got-want) > 0.01 {
			t.Errorf("SQNR(%d) = %.3f, want %.2f", bits, got, want)
		}
	}
}
