package synth_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

// A song's own instruments play where it has them, and every other bank and
// program, percussion included, falls back to the General MIDI bank under
// them. The top bank holds only program 3 of bank 0, at sample level 0.9
// (index 9); bankTable levels say which base preset played.
func TestOverlayFallsBackToBase(t *testing.T) {
	top := bankTable()
	top.Presets, top.Samples = top.Presets[1:2], top.Samples[:1]
	top.Presets[0].Regions[0].Sample = 0
	for i := range top.Samples[0].Data {
		top.Samples[0].Data[i] = 0.9
	}
	unit := unitLevel(t)
	cc := midi.NewControlChange
	for _, tc := range []struct {
		name string
		ch   uint8
		msgs []midi.Message
		want int
	}{
		{"program in top", 0, []midi.Message{program(0, 3)}, 9},
		{"program 0 from base", 0, nil, 1},
		{"program 5 from base", 0, []midi.Message{program(0, 5)}, 3},
		{"bank 1 program 3 from base", 0, []midi.Message{cc(0, 0, 1), program(0, 3)}, 4},
		{"percussion from base", 9, []midi.Message{program(9, 0)}, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := synth.NewRenderer[float32](synthFormat[float32](audio.FloatPCM, 32), synth.Overlay(top, bankTable()))
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range tc.msgs {
				schedule(t, s, 0, m)
			}
			schedule(t, s, 0, on(tc.ch, 60, 127))
			got := int(math.Round(peakOf(render(t, s, 2048), 1500, 2048) / unit))
			if got != tc.want {
				t.Errorf("preset level index %d, want %d", got, tc.want)
			}
		})
	}
}
