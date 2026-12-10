package fourier_test

import (
	"math"
	"math/cmplx"
	"testing"

	"github.com/BeatGlow/audio/dsp/fourier"
)

func closeTo(a, b []complex128) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if cmplx.Abs(a[i]-b[i]) > 1e-9 {
			return false
		}
	}
	return true
}

// IFFT must undo FFT; analysis/resynthesis would otherwise distort audio.
func TestIFFTInvertsFFT(t *testing.T) {
	in := fourier.ToComplex([]float64{1, -2, 3.5, 0, 0.25, 7, -1, 2})
	if out := fourier.IFFT(fourier.FFT(in)); !closeTo(out, in) {
		t.Fatalf("round trip = %v, want %v", out, in)
	}
}

// Circular convolution with a unit impulse returns the signal, a shifted
// impulse rotates it, and mismatched lengths are refused with nil.
func TestConvolve(t *testing.T) {
	x := fourier.ToComplex([]float64{1, 2, 3, 4})
	if got := fourier.Convolve(x, fourier.ToComplex([]float64{1, 0, 0, 0})); !closeTo(got, x) {
		t.Errorf("identity convolution = %v, want %v", got, x)
	}
	want := fourier.ToComplex([]float64{4, 1, 2, 3})
	if got := fourier.Convolve(x, fourier.ToComplex([]float64{0, 1, 0, 0})); !closeTo(got, want) {
		t.Errorf("delayed convolution = %v, want %v", got, want)
	}
	if got := fourier.Convolve(x, x[:2]); got != nil {
		t.Errorf("mismatched lengths returned %v, want nil", got)
	}
}

// A pure cosine in bin k concentrates its energy in bins k and N-k.
func TestFFTPlacesToneInItsBin(t *testing.T) {
	const n, k = 16, 3
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = math.Cos(2 * math.Pi * k * float64(i) / n)
	}
	spectrum := fourier.FFT(fourier.ToComplex(samples))
	for i, v := range spectrum {
		want := 0.0
		if i == k || i == n-k {
			want = n / 2
		}
		if math.Abs(cmplx.Abs(v)-want) > 1e-9 {
			t.Errorf("bin %d magnitude = %v, want %v", i, cmplx.Abs(v), want)
		}
	}
}

func TestToComplexKeepsRealValuesAndZeroImaginary(t *testing.T) {
	got := fourier.ToComplex([]float64{1.5, -2})
	if len(got) != 2 || got[0] != complex(1.5, 0) || got[1] != complex(-2, 0) {
		t.Fatalf("ToComplex = %v", got)
	}
}

func TestReverseBits(t *testing.T) {
	tests := []struct{ in, want uint32 }{{0, 0}, {1, 1}, {2, 1}, {6, 3}, {0b1101, 0b1011}}
	for _, tt := range tests {
		if got := fourier.ReverseBits(tt.in); got != tt.want {
			t.Errorf("ReverseBits(%b) = %b, want %b", tt.in, got, tt.want)
		}
	}
	// FFT input ordering depends on padded reversal within a fixed width.
	if got := fourier.ReverseFirstBits(uint32(1), 3); got != 4 {
		t.Errorf("ReverseFirstBits(1, 3) = %d, want 4", got)
	}
}
