package scan

import (
	"math/rand"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
)

// TestSilenceEnvelopesMatchFullChip checks that feeding the core only the
// gate and ADSR registers leaves every envelope where a chip that gets all
// writes has it, for random gates, rates, waveforms, test and sync bits.
func TestSilenceEnvelopesMatchFullChip(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	cfg := Config{}
	cfg.fill()
	s := newSilence(cfg)
	ref := sid.New(sid.Model6581)
	var pos uint64
	for n := 0; n < 1000; n++ {
		var w []Write
		for k := rng.Intn(6); k > 0; k-- {
			reg := byte(rng.Intn(sid.NumRegs))
			w = append(w, Write{Cycle: uint32(rng.Intn(frame)), Reg: reg, Val: byte(rng.Intn(256))})
		}
		// Keep the writes in cycle order, as a CPU produces them.
		for i := range w {
			for j := i + 1; j < len(w); j++ {
				if w[j].Cycle < w[i].Cycle {
					w[i], w[j] = w[j], w[i]
				}
			}
		}
		s.slice(w, pos, frame)
		for _, x := range w {
			ref.Write(x.Reg, x.Val, pos+uint64(x.Cycle))
		}
		ref.ClockTo(pos + frame)
		pos += frame
		for v := 0; v < 3; v++ {
			if got, want := s.chips[0].Envelope(v), ref.Envelope(v); got != want {
				t.Fatalf("slice %d voice %d: envelope %d, full chip %d", n, v, got, want)
			}
		}
	}
}

// TestSilenceKeepsChipsApart checks that a tune with more SIDs than the
// first four keeps one core per chip, each of the chip's model: chip 5
// releasing its note must not end the note chip 1 holds. PSID v4 and v5
// headers give up to 3 and 16 SIDs (HVSC SID_file_format.txt, "+7A
// secondSIDAddress" and the v5 extension).
func TestSilenceKeepsChipsApart(t *testing.T) {
	models := []sid.Model{sid.Model6581, sid.Model8580, sid.Model6581, sid.Model6581, sid.Model6581, sid.Model8580}
	cfg := Config{Models: models, SilenceFor: 100 * time.Millisecond}
	cfg.fill()
	s := newSilence(cfg)
	note := func(chip uint8, gate byte) []Write {
		return []Write{
			{Chip: chip, Reg: regModeVol, Val: 15},
			{Chip: chip, Reg: 6, Val: 0xF0}, // sustain 15, release 0
			{Chip: chip, Reg: 4, Val: gate},
		}
	}
	var pos uint64
	w := append(note(1, 1), note(5, 1)...)
	for n := 0; n < 100; n++ {
		if _, end := s.slice(w, pos, frame); end {
			t.Fatalf("slice %d: silence while chip 1 holds its note", n)
		}
		w = nil
		if n == 5 {
			w = note(5, 0)
		}
		pos += frame
	}
	if len(s.chips) != len(models) {
		t.Fatalf("%d cores, want one per SID (%d)", len(s.chips), len(models))
	}
	for i, c := range s.chips {
		if c != nil && c.Model() != models[i] {
			t.Errorf("chip %d model %v, want %v", i, c.Model(), models[i])
		}
	}
}
