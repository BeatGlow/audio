package synth_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

// bankTable has one preset per case, each with a constant sample of its own
// level: the peak of a note says which preset played.
func bankTable() *synth.Wavetable {
	type pre struct {
		bank    uint16
		program uint8
	}
	list := []pre{{0, 0}, {0, 3}, {0, 5}, {1, 3}, {1*128 + 2, 3}, {synth.DrumBank, 0}}
	w := &synth.Wavetable{Name: "banks"}
	for i, p := range list {
		d := make([]float32, 4000)
		for j := range d {
			d[j] = float32(i+1) * 0.1
		}
		w.Samples = append(w.Samples, synth.SampleData{Data: d, RateHz: synthRate})
		w.Presets = append(w.Presets, synth.Preset{
			Bank: p.bank, Program: p.program,
			Regions: []synth.Region{{
				KeyHi: 127, VelHi: 127, VelLo: 1, Sample: i, RootKey: 60, ScaleTuning: 100,
				FixedKey: -1, FixedVelocity: -1,
				Loop: synth.RegionLoopContinuous, LoopStart: 100, LoopEnd: 3000,
				VolumeEnvelope: synth.DAHDSR{Release: 0.05},
			}},
		})
	}
	return w
}

// TestSynthBankSelect sends bank select and program change messages
// through the synth. Preset.Bank is the SoundFont bank number: CC 0 picks
// it, and CC 32 only counts for a preset registered at MSB*128+LSB.
func TestSynthBankSelect(t *testing.T) {
	// played reports the level index (1 for 0.1) of the preset that sounds.
	played := func(t *testing.T, ch uint8, msgs ...midi.Message) int {
		t.Helper()
		s, err := synth.NewRenderer[float32](synthFormat[float32](audio.FloatPCM, 32), bankTable())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			schedule(t, s, 0, m)
		}
		schedule(t, s, 0, on(ch, 60, 127))
		buf := render(t, s, 2048)
		// The first preset is the unit: level 0.1 on this channel setup.
		return int(math.Round(peakOf(buf, 1500, 2048) / unitLevel(t)))
	}
	cc := midi.NewControlChange
	for _, tc := range []struct {
		name string
		ch   uint8
		msgs []midi.Message
		want int
	}{
		{"default is bank 0 program 0", 0, nil, 1},
		{"program in bank 0", 0, []midi.Message{program(0, 3)}, 2},
		{"CC 0 of 1 selects SoundFont bank 1", 0, []midi.Message{cc(0, 0, 1), program(0, 3)}, 4},
		{"CC 0 of 1 is not the drum bank", 0, []midi.Message{cc(0, 0, 1), program(0, 0)}, 1},
		{"missing program in bank 1 falls back to bank 0", 0, []midi.Message{cc(0, 0, 1), program(0, 5)}, 3},
		{"CC 32 is ignored without a preset for it", 0, []midi.Message{cc(0, 0, 1), cc(0, 32, 7), program(0, 3)}, 4},
		{"MSB and LSB select a preset registered at MSB*128+LSB", 0, []midi.Message{cc(0, 0, 1), cc(0, 32, 2), program(0, 3)}, 5},
		{"bank select waits for the program change", 0, []midi.Message{program(0, 3), cc(0, 0, 1)}, 2},
		{"channel 10 stays on the drum bank", 9, []midi.Message{cc(9, 0, 1), program(9, 0)}, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := played(t, tc.ch, tc.msgs...); got != tc.want {
				t.Errorf("preset level index %d, want %d", got, tc.want)
			}
		})
	}
}

// unitLevel is the peak of the first preset of bankTable, which has the
// sample level 0.1.
func unitLevel(t *testing.T) float64 {
	t.Helper()
	s, err := synth.NewRenderer[float32](synthFormat[float32](audio.FloatPCM, 32), bankTable())
	if err != nil {
		t.Fatal(err)
	}
	schedule(t, s, 0, on(0, 60, 127))
	return peakOf(render(t, s, 2048), 1500, 2048)
}
