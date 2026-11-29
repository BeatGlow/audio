package dsp_test

import (
	"testing"

	"github.com/BeatGlow/audio/dsp"
	"github.com/BeatGlow/audio/dsp/window"
)

func TestFrequencyPowerCalculatorRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name    string
		samples []float64
		window  window.Window
	}{
		{name: "empty"},
		{name: "single sample", samples: make([]float64, 1)},
		{name: "no interior bins", samples: make([]float64, 2)},
		{name: "not a power of two", samples: make([]float64, 6)},
		{name: "short window", samples: make([]float64, 8), window: window.Window{1, 1, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calculator := dsp.NewFrequencyPowerCalculator[float64](48000, tc.window)
			if got := calculator.Apply(nil, tc.samples); len(got) != 0 {
				t.Fatalf("invalid input produced %v", got)
			}
			marker := dsp.FrequencyPower{Frequency: -1, Magnitude: -1}
			dst := []dsp.FrequencyPower{marker}
			if got := calculator.Apply(dst, tc.samples); len(got) != 0 || dst[0] != marker {
				t.Fatalf("invalid input produced %v and left destination %v", got, dst)
			}
		})
	}
}

func TestFrequencyPowerCalculatorResizesBuffers(t *testing.T) {
	calculator := dsp.NewFrequencyPowerCalculator[float64](48000, nil)
	marker := dsp.FrequencyPower{Frequency: -1, Magnitude: -1}
	dst := []dsp.FrequencyPower{marker, marker, marker, marker}
	got := calculator.Apply(dst[:0], []float64{1, 0, 0, 0})
	want := dsp.FrequencyPower{Frequency: 12000, Magnitude: 1}
	if len(got) != 1 || got[0] != want || dst[0] != want || dst[1] != marker {
		t.Fatalf("4 samples produced %v with destination %v, want one bin %v", got, dst, want)
	}

	// A one-sample impulse has magnitude 1 at every bin.
	got = calculator.Apply(make([]dsp.FrequencyPower, 1), []float64{1, 0, 0, 0, 0, 0, 0, 0})
	if len(got) != 3 {
		t.Fatalf("8 samples produced %d bins, want 3", len(got))
	}
	for i, bin := range got {
		want := dsp.FrequencyPower{Frequency: 6000 * (i + 1), Magnitude: 1}
		if bin != want {
			t.Fatalf("bin %d = %v, want %v", i, bin, want)
		}
	}

	got = calculator.Apply(dst, []float64{0, 0, 0, 0})
	want = dsp.FrequencyPower{Frequency: 12000, Magnitude: 0}
	if len(got) != 1 || got[0] != want || dst[0] != want || dst[1] != marker {
		t.Fatalf("4 silent samples produced %v with destination %v, want one bin %v", got, dst, want)
	}
}
