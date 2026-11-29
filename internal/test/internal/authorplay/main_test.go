package authorplay

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
)

func TestAuthoredWAVPlaysKorobeinikiWithFMEffectsAndPCMDrums(t *testing.T) {
	var output, trace bytes.Buffer
	ctx := t.Context()
	if err := demoplay.RenderWAV(ctx, &output, func(format audio.Format) (audio.Source[float32], int, error) {
		return Arrange(ctx, format, "", 220, &trace)
	}); err != nil {
		t.Fatal(err)
	}
	const rate, frames = 48000, 954240
	left, right, err := demoqa.Stereo16(output.Bytes(), rate, frames)
	if err != nil {
		t.Fatal(err)
	}
	mono := make([]float64, frames)
	var peak float64
	for i := range mono {
		mono[i] = (left[i] + right[i]) * .5
		peak = max(peak, math.Abs(left[i]), math.Abs(right[i]))
	}
	if peak >= .90 {
		t.Fatalf("arrangement has insufficient PCM headroom: %.3f", peak)
	}

	// Independent shorthand score: MIDI key and number of eighth-note rows.
	a := [][2]int{
		{69, 2}, {64, 1}, {65, 1}, {67, 2}, {65, 1}, {64, 1},
		{62, 2}, {62, 1}, {65, 1}, {69, 2}, {67, 1}, {65, 1},
		{64, 3}, {65, 1}, {67, 2}, {69, 2}, {65, 2}, {62, 2}, {62, 3},
	}
	b := [][2]int{
		{67, 3}, {70, 1}, {74, 2}, {72, 1}, {70, 1}, {69, 3}, {65, 1}, {69, 2}, {67, 1}, {65, 1},
		{64, 2}, {64, 1}, {65, 1}, {67, 2}, {69, 2}, {65, 2}, {62, 2}, {62, 3},
	}
	for _, part := range []struct {
		start, rowMS int
		melody       [][2]int
	}{
		{
			1000,
			200,
			a,
		}, {
			7800,
			160,
			b,
		}, {
			13080,
			200,
			a,
		},
	} {
		ms := part.start
		for _, note := range part.melody {
			best, strength := 0, 0.0
			for _, key := range []int{62, 64, 65, 67, 69, 70, 72, 74} {
				hz := 440 * math.Exp2(float64(key-69)/12)
				if level := levelAt(mono, ms+60, 60, hz); level > strength {
					best, strength = key, level
				}
			}
			if best != note[0] || strength < .05 {
				t.Fatalf("melody at %d ms got key %d at level %.3f, want %d", ms, best, strength, note[0])
			}
			ms += note[1] * part.rowMS
		}
		for row := range 32 {
			for tick := range 4 {
				frame := (part.start + row*part.rowMS + tick*part.rowMS/4) * 48
				if boundaryJump(left, frame) > .043 || boundaryJump(right, frame) > .043 {
					t.Fatalf("abrupt tick boundary at frame %d", frame)
				}
			}
		}
	}
	if level := levelAt(mono, 1060, 32, 1320); level < .085 {
		t.Fatalf("FM upper sideband in opening note is too weak: %.3f", level)
	}
	for _, visit := range []struct {
		first, again int
		hz           float64
	}{
		{
			1060,
			13140,
			440,
		}, {
			2660,
			14740,
			293.6647679,
		},
	} {
		first := levelAt(mono, visit.first, 25, visit.hz)
		again := levelAt(mono, visit.again, 25, visit.hz)
		if first < .38 || again/first < .54 || again/first > .66 {
			t.Fatalf("repeat gain at %d/%d ms = %.3f/%.3f; want independent slots at 60%%",
				visit.first, visit.again, first, again)
		}
	}
	for _, part := range []struct {
		start, rowMS int
		long         bool
	}{{
		1000,
		200,
		true,
	}, {
		7800,
		160,
		false,
	}, {
		13080,
		200,
		true,
	}} {
		for row := 0; row < 32; row += 4 {
			start := part.start + row*part.rowMS
			attack := levelAt(mono, start+35, 60, 59)
			tail := levelAt(mono, start+200, 60, 49)
			if attack < .055 || part.long && tail < .025 || !part.long && tail > .017 {
				t.Fatalf("kick at %d ms: attack %.3f, tail %.3f, long %t", start, attack, tail, part.long)
			}
		}
	}
	if early, delayed := levelAt(mono, 7805, 25, 392), levelAt(mono, 7864, 25, 392); early > .025 || delayed < .1 {
		t.Fatalf("delayed lead early %.3f, after delay %.3f", early, delayed)
	}
	if first, again := levelAt(mono, 8765, 26, 587.3295358), levelAt(mono, 8845, 26, 587.3295358); first < .07 || again < .07 {
		t.Fatalf("FM ornament retrigger levels %.3f and %.3f", first, again)
	}
	for _, expected := range []string{"preview A4 at 440 Hz", "position {Order:0 Row:1 Tick:3}", "restart {Order:0 Row:0 Tick:0}", "opening PCM matches"} {
		if !strings.Contains(trace.String(), expected) {
			t.Fatalf("playhead trace missing %q: %s", expected, trace.String())
		}
	}
}

func levelAt(samples []float64, ms, length int, hz float64) float64 {
	return demoqa.BandLevel(samples[ms*48:(ms+length)*48], hz, 48000)
}

// Subtract the nearby slope so bright FM harmonics aren't mistaken for clicks.
func boundaryJump(samples []float64, frame int) float64 {
	before := samples[frame-1] - samples[frame-2]
	after := samples[frame+1] - samples[frame]
	return math.Abs(samples[frame] - samples[frame-1] - .5*(before+after))
}
