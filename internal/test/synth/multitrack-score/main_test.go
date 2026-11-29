package main

import (
	"bytes"
	"math"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
)

func TestScoreWAVHasMelodyKicksStereoMotionAndFinalTail(t *testing.T) {
	var output bytes.Buffer
	ctx := t.Context()
	if err := demoplay.RenderWAV(ctx, &output, func(format audio.Format) (audio.Source[float32], int, error) {
		return newScore(ctx, format, "", 220)
	}); err != nil {
		t.Fatal(err)
	}
	const rate, frames = 48000, 549120
	left, right, err := demoqa.Stereo16(output.Bytes(), rate, frames)
	if err != nil {
		t.Fatal(err)
	}
	mono := make([]float64, frames)
	for i := range mono {
		mono[i] = (left[i] + right[i]) / 2
	}
	keys := []int{64, 64, 65, 67, 67, 65, 64, 62, 60, 60, 62, 64, 64, 62, 62,
		64, 64, 65, 67, 67, 65, 64, 62, 60, 60, 62, 64, 62, 60, 60}
	frame := 0
	for i, want := range keys {
		best, strength := 0, 0.0
		for _, key := range []int{60, 62, 64, 65, 67} {
			hz := 440 * math.Exp2(float64(key-69)/12)
			if level := demoqa.BandLevel(mono[frame+3120:frame+6000], hz, rate); level > strength {
				best, strength = key, level
			}
		}
		if best != want || strength < .035 {
			t.Fatalf(
				"melody note %d at frame %d: got key %d at %.3f, want %d",
				i+1,
				frame,
				best,
				strength,
				want,
			)
		}
		frame += 16800
		if i == 14 || i == 29 {
			frame += 16800
		}
	}
	for measure := range 8 {
		for _, beatFrame := range []int{0, 33600} {
			start := measure*67200 + beatFrame
			early := demoqa.BandLevel(mono[start+1680:start+4560], 59, rate)
			tail := demoqa.BandLevel(mono[start+9600:start+12480], 49, rate)
			long := measure/2%2 == 0
			if early < .045 || (long && tail < .025) || (!long && tail > .018) {
				t.Fatalf("kick at frame %d: attack %.3f, tail %.3f, long %t", start, early, tail, long)
			}
		}
	}
	for _, window := range []struct {
		frame      int
		leftLouder bool
	}{
		{
			frame:      271680,
			leftLouder: true,
		},
		{
			frame:      280320,
			leftLouder: false,
		},
	} {
		var delta float64
		for i := window.frame; i < window.frame+720; i++ {
			delta += math.Abs(left[i]) - math.Abs(right[i])
		}
		if (window.leftLouder && delta < 10) || (!window.leftLouder && delta > -10) {
			t.Fatalf("stereo motion at frame %d: channel difference %.3f", window.frame, delta)
		}
	}
	if peak(mono[538560:540000]) < .035 || peak(mono[547200:]) != 0 {
		t.Fatal("expected an audible release after the last bar and silence before the score ends")
	}
}

func peak(samples []float64) float64 {
	var result float64
	for _, sample := range samples {
		result = max(result, math.Abs(sample))
	}
	return result
}
