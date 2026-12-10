package sid

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// The fitted tables only pull lines down: the selectors short a line to
// ground when its input bit is 0, so an output bit is never set where the
// AND of the waveforms is clear (combined-waveforms README, NOTES.md S4 to
// S6). An input of zero stays zero, and without noise an input of all ones stays
// all ones.
func TestFittedTablesPullDown(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		tabs := fitTables(m)
		for _, sel := range fitSel {
			tbl := tabs[sel]
			if tbl == nil {
				t.Fatalf("%v sel %d: no table", m, sel)
			}
			if tbl[0] != 0 || sel&SelNoise == 0 && tbl[0xfff] != 0xfff {
				t.Errorf("%v sel %d: table[0] = %#x, table[0xfff] = %#x", m, sel, tbl[0], tbl[0xfff])
			}
			for s, o := range tbl {
				if o&^uint16(s) != 0 {
					t.Fatalf("%v sel %d: input %#03x gives %#03x, which has a bit the input lacks", m, sel, s, o)
				}
			}
		}
	}
}

// The noise selector grounds lines but connects none, so adding noise to a
// combination keeps its network: the output for an input word does not
// change. Triangle or sawtooth alone with noise has no network and gives
// the AND.
func TestFittedNoiseKeepsNetwork(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		for sel := uint8(1); sel < 8; sel++ {
			if sel&(sel-1) == 0 {
				continue
			}
			w := Waves{Triangle: 0x5a5, Sawtooth: 0xdb6, Pulse: 0xfff, Noise: 0xff0}
			for s := uint16(0); s < 4096; s += 16 {
				w.Noise = s
				with := CombineFitted(m, sel|SelNoise, w)
				in := fitInput(sel|SelNoise, w)
				if without := fitTables(m)[sel][in]; with != without {
					t.Fatalf("%v sel %d noise %#03x: %#03x, without noise %#03x", m, sel, s, with, without)
				}
			}
		}
		for _, sel := range []uint8{SelTriangle, SelSawtooth} {
			w := Waves{Triangle: 0xf0f, Sawtooth: 0xff0, Noise: 0xab0}
			if got, want := CombineFitted(m, sel|SelNoise, w), CombineAND(m, sel|SelNoise, w); got != want {
				t.Errorf("%v sel %d: %#03x, want the AND %#03x", m, sel|SelNoise, got, want)
			}
		}
	}
}

// TestFittedTablesGolden pins the tables built from the fitted parameters.
// A change means the parameters or the formula changed. Guard only; the
// rule tests are the other tests in this file.
func TestFittedTablesGolden(t *testing.T) {
	want := map[Model]string{
		Model6581: "16852198bada33cd549f0bc7ac248828",
		Model8580: "045b82a4474a1b420affe606f8a2a1de",
	}
	for _, m := range []Model{Model6581, Model8580} {
		h := sha256.New()
		var b [2]byte
		for _, tbl := range fitTables(m) {
			if tbl == nil {
				continue
			}
			for _, o := range tbl {
				binary.LittleEndian.PutUint16(b[:], o)
				h.Write(b[:])
			}
		}
		if got := hex.EncodeToString(h.Sum(nil))[:32]; got != want[m] {
			t.Errorf("%v: table hash %s, want %s", m, got, want[m])
		}
	}
}

// With sawtooth selected the triangle XOR is disabled, so ring modulation
// does not change a sawtooth plus triangle waveform (README of
// combined-waveforms: the triangle is the sawtooth shifted left by one).
func TestFittedSawtoothTriangleIgnoresRing(t *testing.T) {
	waves := func(m Model, ring byte) []uint16 {
		c := New(m)
		setFreq(c, 0, 0x1234, 0)
		setFreq(c, 2, 0x0777, 0)
		c.Write(reg(0, rCtrl), 0x20, 0)
		c.Write(reg(2, rCtrl), 0x30|ring, 0)
		var w []uint16
		for i := 0; i < 5000; i++ {
			c.Clock(7)
			w = append(w, c.Wave(2))
		}
		return w
	}
	for _, m := range []Model{Model6581, Model8580} {
		plain, ring := waves(m, 0), waves(m, ctrlRing)
		for i := range plain {
			if plain[i] != ring[i] {
				t.Fatalf("%v: sample %d differs with ring modulation", m, i)
			}
		}
	}
}

// A pulse that is low gives 0 whatever it is combined with.
func TestFittedPulseLowIsZero(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		for _, sel := range []byte{SelTriangle | SelPulse, SelSawtooth | SelPulse, SelTriangle | SelSawtooth | SelPulse} {
			c := New(m)
			setFreq(c, 2, 0x0123, 0)
			c.Write(reg(2, rPwHi), 0x0f, 0)
			c.Write(reg(2, rPwLo), 0xff, 0)
			c.Write(reg(2, rCtrl), sel<<4, 0)
			for i := 0; i < 3000; i++ {
				c.Clock(5)
				if c.Phase(2)>>12 < 0xfff && c.Wave(2) != 0 {
					t.Fatalf("%v sel %d: wave %#x with the pulse low", m, sel, c.Wave(2))
				}
			}
		}
	}
}

// On the 6581 the sawtooth MSB line is the oscillator MSB adder output, so
// a combined waveform that pulls it low clears the accumulator MSB (VICE
// bug 1887, combined-waveforms README; NOTES.md S6, S7). The 8580 latches
// the MSB before the selector, and so does the 6581 with a plain AND.
func TestMSBWriteBack(t *testing.T) {
	run := func(m Model, comb Combiner, ctrl byte) uint32 {
		c := New(m)
		c.SetCombiner(comb)
		setFreq(c, 2, 0x4000, 0)
		c.Write(reg(2, rPwHi), 0, 0)
		c.Write(reg(2, rCtrl), ctrl, 0)
		var max uint32
		for i := 0; i < 700; i++ {
			c.Clock(1)
			max = max32(max, c.Phase(2))
		}
		return max
	}
	const pulseSaw = (SelPulse | SelSawtooth) << 4
	if got := run(Model6581, nil, pulseSaw); got > accMSB+0x4000 {
		t.Errorf("6581 pulse+sawtooth: accumulator reached %#x, the MSB should be cleared once set", got)
	}
	for _, c := range []struct {
		name string
		m    Model
		comb Combiner
		ctrl byte
	}{
		{"8580 pulse+sawtooth", Model8580, nil, pulseSaw},
		{"6581 AND", Model6581, CombineAND, pulseSaw},
		{"6581 sawtooth alone", Model6581, nil, SelSawtooth << 4},
	} {
		if got := run(c.m, c.comb, c.ctrl); got < 0xa00000 {
			t.Errorf("%s: accumulator stops at %#x, want the MSB to stay set", c.name, got)
		}
	}
}

func max32(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}
