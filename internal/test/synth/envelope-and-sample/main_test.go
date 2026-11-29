package main

import (
	"bytes"
	"math"
	"testing"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
)

func TestWAVDemoPlaysFrereJacquesWithBothKickSounds(t *testing.T) {
	var output bytes.Buffer
	if err := demoplay.RenderWAV(t.Context(), &output, phrase); err != nil {
		t.Fatal(err)
	}
	const rate, frames = 48000, 614400
	left, right, err := demoqa.Stereo16(output.Bytes(), rate, frames)
	if err != nil {
		t.Fatal(err)
	}
	mono := make([]float64, frames)
	for i := range mono {
		mono[i] = (left[i] + right[i]) / 2
	}

	melody := []int{
		60, 62, 64, 60, 60, 62, 64, 60, 64, 65, 67, 64, 65, 67,
		67, 69, 67, 65, 64, 60, 67, 69, 67, 65, 64, 60, 60, 55, 60, 60, 55, 60,
	}
	units := []int{
		2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 4, 2, 2, 4,
		1, 1, 1, 1, 2, 2, 1, 1, 1, 1, 2, 2, 2, 2, 4, 2, 2, 4,
	}
	frame := 0
	for i, want := range melody {
		window := mono[frame+2160 : frame+5040]
		best, strength := 0, 0.0
		for _, key := range []int{55, 60, 62, 64, 65, 67, 69} {
			hz := 440 * math.Exp2(float64(key-69)/12)
			if value := demoqa.BandLevel(window, hz, rate); value > strength {
				best, strength = key, value
			}
		}
		if best != want || strength < .015 {
			t.Fatalf(
				"melody note %d at frame %d: got key %d at %.3f, want key %d",
				i+1,
				frame,
				best,
				strength,
				want,
			)
		}
		frame += units[i] * 9600
	}

	for bar := range 8 {
		for _, ms := range []int{0, 800} {
			start := (1600*bar + ms) * 48
			early := demoqa.BandLevel(mono[start+1680:start+4560], 59, rate)
			tail := demoqa.BandLevel(mono[start+9600:start+12480], 49, rate)
			longKick := (bar/2)%2 == 0
			if early < .05 || (longKick && tail < .025) || (!longKick && tail > .02) {
				t.Fatalf(
					"kick at bar %d + %dms: early %.3f, tail %.3f, long kick %t",
					bar+1,
					ms,
					early,
					tail,
					longKick,
				)
			}
		}
	}
}
