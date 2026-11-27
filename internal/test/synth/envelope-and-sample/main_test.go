package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/BeatGlow/audio/internal/test/synth/internal/demoplay"
)

func TestWAVDemoPlaysFrereJacquesWithBothKickSounds(t *testing.T) {
	var output bytes.Buffer
	if err := demoplay.RenderWAV(t.Context(), &output, phrase); err != nil {
		t.Fatal(err)
	}
	const rate, frames = 48000, 614400
	wav := output.Bytes()
	le := binary.LittleEndian
	if len(wav) != 44+4*frames || string(wav[:4]) != "RIFF" ||
		string(wav[8:12]) != "WAVE" || le.Uint16(wav[22:]) != 2 ||
		le.Uint32(wav[24:]) != rate || le.Uint16(wav[34:]) != 16 ||
		le.Uint32(wav[40:]) != 4*frames {
		t.Fatal("expected 12.8 seconds of stereo 48 kHz, 16-bit PCM")
	}
	mono := make([]float64, frames)
	for i := range mono {
		offset := 44 + 4*i
		left, right := int16(le.Uint16(wav[offset:])), int16(le.Uint16(wav[offset+2:]))
		mono[i] = (float64(left) + float64(right)) / 65536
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
			if value := bandLevel(window, hz, rate); value > strength {
				best, strength = key, value
			}
		}
		if best != want || strength < .015 {
			t.Fatalf("melody note %d at frame %d: got key %d at %.3f, want key %d", i+1, frame, best, strength, want)
		}
		frame += units[i] * 9600
	}

	for bar := range 8 {
		for _, ms := range []int{0, 800} {
			start := (1600*bar + ms) * 48
			early := bandLevel(mono[start+1680:start+4560], 59, rate)
			tail := bandLevel(mono[start+9600:start+12480], 49, rate)
			longKick := (bar/2)%2 == 0
			if early < .05 || (longKick && tail < .025) || (!longKick && tail > .02) {
				t.Fatalf("kick at bar %d + %dms: early %.3f, tail %.3f, long kick %t", bar+1, ms, early, tail, longKick)
			}
		}
	}
}

func bandLevel(samples []float64, hz float64, rate int) float64 {
	turn := 2 * math.Pi * hz / float64(rate)
	var real, imag float64
	for i, sample := range samples {
		window := .5 - .5*math.Cos(2*math.Pi*float64(i)/float64(len(samples)-1))
		real += sample * window * math.Cos(turn*float64(i))
		imag += sample * window * math.Sin(turn*float64(i))
	}
	return 4 * math.Hypot(real, imag) / float64(len(samples))
}
