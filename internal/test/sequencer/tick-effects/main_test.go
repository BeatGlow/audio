package main

import (
	"bytes"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
)

func TestTrackerDemoRendersMelodyKicksFlowAndReleaseTail(t *testing.T) {
	var output, trace bytes.Buffer
	ctx := t.Context()
	if err := demoplay.RenderWAV(ctx, &output, func(format audio.Format) (audio.Source[float32], int, error) {
		return arrange(ctx, format, "", 220, &trace, 1)
	}); err != nil {
		t.Fatal(err)
	}
	const rate, frames = 48000, 641280
	left, right, err := demoqa.Stereo16(output.Bytes(), rate, frames)
	if err != nil {
		t.Fatal(err)
	}
	for _, plane := range [][]float64{left, right} {
		if peak(plane) >= .90 || maxStep(plane) > .035 {
			t.Fatalf(
				"demo has insufficient headroom or an abrupt sample step: peak %.4f, step %.4f",
				peak(plane),
				maxStep(plane),
			)
		}
	}
	mono := make([]float64, frames)
	for i := range mono {
		mono[i] = (left[i] + right[i]) / 2
	}

	// The introductory score leads into the two opening phrases, the rising
	// phrases, the faster middle phrases, and the two bell phrases.
	notes := []struct{ key, ms int }{
		{
			60,
			0,
		}, {
			62,
			200,
		}, {
			64,
			400,
		},
		{
			60,
			800,
		}, {
			62,
			1200,
		}, {
			64,
			1600,
		}, {
			60,
			2000,
		},
		{
			60,
			2400,
		}, {
			62,
			2800,
		}, {
			64,
			3200,
		}, {
			60,
			3600,
		},
		{
			64,
			4000,
		}, {
			65,
			4400,
		}, {
			67,
			4800,
		},
		{
			64,
			5600,
		}, {
			65,
			6000,
		}, {
			67,
			6400,
		},
		{
			67,
			7200,
		}, {
			69,
			7360,
		}, {
			67,
			7520,
		}, {
			65,
			7680,
		}, {
			64,
			7840,
		}, {
			60,
			8160,
		},
		{
			67,
			8480,
		}, {
			69,
			8640,
		}, {
			67,
			8800,
		}, {
			65,
			8960,
		}, {
			64,
			9120,
		}, {
			60,
			9440,
		},
		{
			60,
			9760,
		}, {
			55,
			10160,
		}, {
			60,
			10560,
		}, {
			60,
			11360,
		}, {
			55,
			11760,
		}, {
			60,
			12160,
		},
	}
	for _, note := range notes {
		start := note.ms * 48
		got, strength := 0, 0.0
		for _, key := range []int{55, 60, 62, 64, 65, 67, 69} {
			hz := 440 * math.Exp2(float64(key-69)/12)
			if level := demoqa.BandLevel(mono[start+2880:start+5760], hz, rate); level > strength {
				got, strength = key, level
			}
		}
		if got != note.key || strength < .025 {
			t.Fatalf("note at %d ms = key %d at %.3f, want key %d", note.ms, got, strength, note.key)
		}
	}
	for _, kick := range []struct {
		ms   int
		long bool
	}{
		{
			800,
			true,
		}, {
			1600,
			true,
		}, {
			2400,
			false,
		}, {
			3300,
			false,
		}, {
			5600,
			false,
		}, {
			7200,
			true,
		},
		{
			8480,
			false,
		}, {
			9760,
			true,
		}, {
			11360,
			false,
		},
	} {
		start := kick.ms * 48
		attack := demoqa.BandLevel(mono[start+1680:start+4560], 59, rate)
		tail := demoqa.BandLevel(mono[start+9600:start+12480], 49, rate)
		if attack < .065 || kick.long && tail < .027 || !kick.long && tail > .014 {
			t.Fatalf("kick at %d ms: attack %.3f, tail %.3f, long %t", kick.ms, attack, tail, kick.long)
		}
	}
	delayed := 3200 * 48
	if early := demoqa.BandLevel(mono[delayed+1680:delayed+4560], 59, rate); early > .016 {
		t.Fatalf("delayed kick sounded at row start: %.3f", early)
	}

	key64 := 440 * math.Exp2(-5.0/12)
	earlyPan, latePan := 7860*48, 8100*48
	if l, r := demoqa.BandLevel(left[earlyPan:earlyPan+960], key64, rate),
		demoqa.BandLevel(right[earlyPan:earlyPan+960], key64, rate); l <= r {
		t.Fatalf("lead did not start on the left: %.3f <= %.3f", l, r)
	}
	if l, r := demoqa.BandLevel(left[latePan:latePan+960], key64, rate),
		demoqa.BandLevel(right[latePan:latePan+960], key64, rate); l >= r {
		t.Fatalf("lead did not move to the right: %.3f >= %.3f", l, r)
	}
	if peak(mono[13020*48:13040*48]) < .045 || peak(mono[13300*48:]) != 0 {
		t.Fatal("expected a release after the final note and silence at song end")
	}

	for _, line := range []string{
		"restart {Order:0 Row:0 Tick:0} at 48000 Hz",
		"order 0 row 0 frame 76800 key 60 speed 4",
		"order 4 row 1 frame 314880 key 69 speed 2",
		"order 7 row 1 frame 430080 key 60 speed 4",
		"order 8 row 4 frame 583680 key 0 speed 4",
	} {
		if !strings.Contains(trace.String(), line) {
			t.Fatalf("trace is missing %q", line)
		}
	}
	if strings.Contains(trace.String(), "order 6 row") {
		t.Fatal("combined jump and break visited the skipped order")
	}
}

func TestTrackerDemoRepeatPreservesTheRenderedPass(t *testing.T) {
	var output bytes.Buffer
	ctx := t.Context()
	if err := demoplay.RenderWAV(ctx, &output, func(format audio.Format) (audio.Source[float32], int, error) {
		return arrange(ctx, format, "", 220, io.Discard, 2)
	}); err != nil {
		t.Fatal(err)
	}
	const introFrames, passFrames = 38400, 602880
	const passBytes = 4 * passFrames
	wav := output.Bytes()
	if _, _, err := demoqa.Stereo16(wav, 48000, introFrames+2*passFrames); err != nil {
		t.Fatal(err)
	}
	passes := wav[44+4*introFrames:]
	if !bytes.Equal(passes[:passBytes], passes[passBytes:]) {
		t.Fatal("repeat differs from the first sequencer pass")
	}
}

func peak(samples []float64) float64 {
	var result float64
	for _, sample := range samples {
		result = max(result, math.Abs(sample))
	}
	return result
}

func maxStep(samples []float64) float64 {
	var result float64
	for i := 1; i < len(samples); i++ {
		result = max(result, math.Abs(samples[i]-samples[i-1]))
	}
	return result
}
