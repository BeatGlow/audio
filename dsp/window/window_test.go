package window_test

import (
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/dsp/window"
)

func TestSymmetricAndPeriodicWindows(t *testing.T) {
	for _, tc := range []struct {
		name        string
		generate    window.GeneratorFunc
		periodic    bool
		coefficient func(phase float64) float64
	}{
		{
			"Hann",
			window.Hann,
			false,
			hann,
		},
		{
			"PeriodicHann",
			window.PeriodicHann,
			true,
			hann,
		},
		{
			"Hamming",
			window.Hamming,
			false,
			hamming,
		},
		{
			"PeriodicHamming",
			window.PeriodicHamming,
			true,
			hamming,
		},
		{
			"Blackman",
			window.Blackman,
			false,
			func(phase float64) float64 { return 0.42 - 0.5*math.Cos(phase) + 0.08*math.Cos(2*phase) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.generate(0); len(got) != 0 {
				t.Errorf("0 points = %v, want an empty window", got)
			}
			if got := tc.generate(1); !slices.Equal(got, window.Window{1}) {
				t.Errorf("1 point = %v, want [1]", got)
			}
			// Include sizes with and without precomputed coefficients.
			for _, size := range []int{2, 7, 8, 100, 1024, 8192, 10000} {
				period := size - 1
				if tc.periodic {
					period = size
				}
				got := tc.generate(size)
				if len(got) != size {
					t.Fatalf("window has %d points, want %d", len(got), size)
				}
				for i, value := range got {
					want := tc.coefficient(2 * math.Pi * float64(i) / float64(period))
					if !(math.Abs(value-want) <= 1e-12) {
						t.Fatalf("size %d point %d = %.17g, want %.17g", size, i, value, want)
					}
				}
			}
		})
	}
}

func TestRectangular(t *testing.T) {
	for _, size := range []int{0, 1, 7, 8} {
		got := window.Rectangular(size)
		if !slices.Equal(got, slices.Repeat(window.Window{1}, size)) {
			t.Errorf("Rectangular(%d) = %v", size, got)
		}
	}
}

func hann(phase float64) float64 { return 0.5 - 0.5*math.Cos(phase) }

func hamming(phase float64) float64 { return 0.54 - 0.46*math.Cos(phase) }

// Apply scales samples in place and New picks the generator output for a
// supported size; spectrum analysis would otherwise use the wrong block size.
func TestWindowApplyAndNew(t *testing.T) {
	w := window.New(window.Hann, 256)
	if len(w) != 256 {
		t.Fatalf("New(Hann, 256) has %d points", len(w))
	}
	samples := make([]float64, 256)
	for i := range samples {
		samples[i] = 2
	}
	w.Apply(samples)
	for i, v := range samples {
		if v != 2*w[i] {
			t.Fatalf("sample %d = %v, want %v", i, v, 2*w[i])
		}
	}
	if got := window.GeneratorFunc(window.Rectangular).Generate(8); len(got) != 8 || got[3] != 1 {
		t.Fatalf("Generate = %v", got)
	}
}
