package filter

import (
	"math"
	"testing"
)

func TestPassFilters(t *testing.T) {
	const rate = 8000
	// A 100 Hz tone and a quieter 3 kHz tone.
	src := make([]float64, 800)
	low := make([]float64, len(src))
	high := make([]float64, len(src))
	for i := range src {
		low[i] = math.Sin(2 * math.Pi * 100 * float64(i) / rate)
		high[i] = .5 * math.Sin(2*math.Pi*3000*float64(i)/rate)
		src[i] = low[i] + high[i]
	}

	for _, tc := range []struct {
		name   string
		filter func(dst, src []float64, cutOffFrequency float64, sampleRate int) []float64
		want   []float64
	}{
		{"low-pass", LowPass, low},
		{"high-pass", HighPass, high},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.filter(nil, src, 1000, rate)
			if len(got) != len(src) {
				t.Fatalf("got %d samples, want %d", len(got), len(src))
			}
			// The linear-phase filter delays the signal by half its taps.
			for i := passTaps; i < len(got); i++ {
				if want := tc.want[i-passTaps/2]; math.Abs(got[i]-want) > .01 {
					t.Fatalf("sample %d = %f, want %f", i, got[i], want)
				}
			}
			if tc.filter(nil, src[:passTaps+1], 1000, rate) != nil {
				t.Error("input no longer than the filter produced output")
			}
		})
	}
}
