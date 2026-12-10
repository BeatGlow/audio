package opl

import (
	"math"
	"testing"
)

// Rhythm slot register offsets (S: YM3812 application manual, page 20,
// Table 3-9: slots 13 and 16 BD, 14 HH, 17 SD, 15 TOM, 18 TC).
const (
	slotBD1, slotHH, slotTOM, slotBD2, slotSD, slotTC = 0x10, 0x11, 0x12, 0x13, 0x14, 0x15
)

// rhythmSetup sets every rhythm slot to AR 15, DR 0, sustained, MULT 1, TL
// 0, with channel 7 to 9 frequencies whose ratio is not simple.
func rhythmSetup(c *Chip) {
	writeAll(c, [][2]uint16{{0x01, 0x20}})
	for _, s := range []uint16{slotBD1, slotHH, slotTOM, slotBD2, slotSD, slotTC} {
		writeAll(c, [][2]uint16{{0x20 + s, 0x21}, {0x40 + s, 0x00}, {0x60 + s, 0xf0}, {0x80 + s, 0x07}})
	}
	writeAll(c, [][2]uint16{
		{0x40 + slotBD1, 0x10},
		{0xa6, 0x58}, {0xb6, 0x0d},
		{0xa7, 0xa3}, {0xb7, 0x0d},
		{0xa8, 0xb7}, {0xb8, 0x0a},
	})
}

func rhythmChip(v Variant, writes ...[][2]uint16) *Chip {
	c := New(v)
	rhythmSetup(c)
	writeAll(c, writes...)
	return c
}

// Rhythm mode needs $BD bit 5; bits 0 to 4 alone key nothing and leave
// channels 7 to 9 melodic (S: YM3812 application manual, page 20, 3-1-10).
func TestRhythmBitsNeedRhythmMode(t *testing.T) {
	keys := [][2]uint16{{0xb6, 0x2d}, {0xb7, 0x2d}, {0xb8, 0x2a}}
	for _, v := range []Variant{YM3526, Y8950, YM3812, YMF262} {
		plain := rhythmChip(v, keys)
		bits := rhythmChip(v, keys, [][2]uint16{{0xbd, 0x1f}})
		a, _ := render(plain, 4000)
		b, _ := render(bits, 4000)
		if !equal(a, b) || rms(a) == 0 {
			t.Errorf("%v: $BD bits 0 to 4 without bit 5 change the melodic output", v)
		}
		silent := rhythmChip(v, [][2]uint16{{0xbd, 0x1f}})
		if s, _ := render(silent, 4000); rms(s) != 0 {
			t.Errorf("%v: $BD bits 0 to 4 without bit 5 sound", v)
		}
	}
}

// Each $BD bit keys the slots of Table 3-9 (S: YM3812 application manual,
// page 20, 3-1-10 and Table 3-9): the instrument is silenced by TL 63 on
// its own slot and by no other.
func TestRhythmSlots(t *testing.T) {
	for _, tc := range []struct {
		name string
		bit  uint16
		slot uint16
	}{
		{"BD", 0x10, slotBD2}, {"SD", 0x08, slotSD}, {"TOM", 0x04, slotTOM},
		{"TC", 0x02, slotTC}, {"HH", 0x01, slotHH},
	} {
		on := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x20 | tc.bit}})
		level := dB(raw(on, 4000))
		if level < -30 {
			t.Errorf("%s: silent (%.1f dB)", tc.name, level)
		}
		for _, s := range []uint16{slotBD2, slotHH, slotTOM, slotSD, slotTC} {
			muted := rhythmChip(YM3812, [][2]uint16{{0x40 + s, 0x3f}, {0xbd, 0x20 | tc.bit}})
			m := dB(raw(muted, 4000))
			if s == tc.slot && m > level-40 {
				t.Errorf("%s: TL 63 on slot %#x leaves %.1f dB of %.1f dB", tc.name, s, m, level)
			}
			if s != tc.slot && math.Abs(m-level) > 0.01 {
				t.Errorf("%s: TL 63 on slot %#x changes the level to %.1f dB from %.1f dB", tc.name, s, m, level)
			}
		}
	}
}

// The bass drum is channel 7's FM pair at twice the melodic level (S: FM,
// YM3812 application manual, page 28, 5-4; W: Nuked OPL3, MAME fmopl and
// AdLibEmu renders put the bass drum 6.0 dB above the same channel played
// melodically).
func TestRhythmBassDrumLevel(t *testing.T) {
	melodic := rhythmChip(YM3812, [][2]uint16{{0xb6, 0x2d}})
	bd := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x30}})
	m := raw(melodic, 4000)
	r := raw(bd, 4000)
	for i := range m {
		if math.Abs(r[i]-2*m[i]) > 1e-6 {
			t.Fatalf("frame %d: bass drum %v, melodic %v", i, r[i], m[i])
		}
	}
	if rms32(r) == 0 {
		t.Fatal("bass drum silent")
	}
}

func rms32(x []float64) float64 {
	s := 0.0
	for _, v := range x {
		s += v * v
	}
	return math.Sqrt(s / float64(len(x)))
}

// With CNT set the bass drum is its carrier alone: the modulator neither
// modulates nor sounds (W: Nuked OPL3, MAME fmopl and AdLibEmu renders put
// it at the level of a lone carrier).
func TestRhythmBassDrumConnection(t *testing.T) {
	loud := rhythmChip(YM3812, [][2]uint16{{0xc6, 0x01}, {0x40 + slotBD1, 0x00}, {0xbd, 0x30}})
	quiet := rhythmChip(YM3812, [][2]uint16{{0xc6, 0x01}, {0x40 + slotBD1, 0x3f}, {0xbd, 0x30}})
	fm := rhythmChip(YM3812, [][2]uint16{{0xc6, 0x00}, {0x40 + slotBD1, 0x00}, {0xbd, 0x30}})
	a, _ := render(loud, 4000)
	b, _ := render(quiet, 4000)
	c, _ := render(fm, 4000)
	if !equal(a, b) {
		t.Error("the modulator changes a bass drum with CNT set")
	}
	if equal(a, c) {
		t.Error("CNT does not change the bass drum")
	}
}

// The top cymbal and high hat sign follows (a2^a7) | (a3^b5) | (b3^b5) of
// the high hat slot phase a and the top cymbal slot phase b (C: follows the
// die-modelled reference where the datasheet is silent; the truth table
// fitted on every sample of Nuked OPL3 renders is positive only for b5 b3
// a7 a3 a2 = 00000, 00101, 11010 and 11111).
func TestCymbalPhase(t *testing.T) {
	positive := map[int]bool{0b00000: true, 0b00101: true, 0b11010: true, 0b11111: true}
	for key := range 32 {
		a2, a3, a7, b3, b5 := key&1, key>>1&1, key>>2&1, key>>3&1, key>>4&1
		a := a2<<2 | a3<<3 | a7<<7
		b := b3<<3 | b5<<5
		if got, want := cymbalPhase(a, b), 1; positive[key] {
			if got != 0 {
				t.Errorf("key %05b: r = %d, want 0", key, got)
			}
		} else if got != want {
			t.Errorf("key %05b: r = %d, want 1", key, got)
		}
	}
}

// The noise of the high hat follows s[n] = s[n-1] ^ s[n-8] ^ s[n-9] ^
// s[n-23] per sample with period 2^23 - 1, and the snare drum's is the same
// sequence 3495253 samples later, that is 3/36 of a sample (C: follows the
// die-modelled reference where the datasheet is silent; Berlekamp-Massey
// and sequence positions of the high hat and snare drum noise of Nuked OPL3
// renders).
func TestRhythmNoise(t *testing.T) {
	const n, shift = 4000, 3495253
	hh := make([]int, n)
	x := uint32(noiseSeed)
	for i := range hh {
		hh[i], _ = noiseBits(x)
		x = noiseStep(x)
	}
	for i := 23; i < n; i++ {
		if hh[i] != hh[i-1]^hh[i-8]^hh[i-9]^hh[i-23] {
			t.Fatalf("sample %d breaks the recurrence", i)
		}
	}
	y := noiseJump(noiseSeed, shift)
	x = noiseSeed
	for i := range n {
		if _, sd := noiseBits(x); sd != hh0(y) {
			t.Fatalf("sample %d: snare drum noise is not the high hat noise %d samples later", i, shift)
		}
		x, y = noiseStep(x), noiseStep(y)
	}
	if noiseJump(noiseSeed, noisePeriod) != noiseSeed || noiseJump(noiseSeed, noisePeriod/3) == noiseSeed {
		t.Error("noise period is not 2^23 - 1")
	}
}

func hh0(x uint32) int {
	hh, _ := noiseBits(x)
	return hh
}

// noiseJump is noiseStep repeated.
func TestNoiseJump(t *testing.T) {
	x := uint32(noiseSeed)
	for i := range uint64(5000) {
		if got := noiseJump(noiseSeed, i); got != x {
			t.Fatalf("jump %d: %#x, want %#x", i, got, x)
		}
		x = noiseStep(x)
	}
}

// Turning rhythm mode on later gives the noise it would have had if it had
// run from the start: the generator runs whatever the mode.
func TestRhythmNoiseRunsWhileOff(t *testing.T) {
	early := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x20}})
	late := rhythmChip(YM3812)
	render(early, 3000)
	render(late, 3000)
	writeAll(early, [][2]uint16{{0xbd, 0x2b}})
	writeAll(late, [][2]uint16{{0xbd, 0x2b}})
	a, _ := render(early, 4000)
	b, _ := render(late, 4000)
	if !equal(a, b) || rms(a) == 0 {
		t.Error("the noise depends on when rhythm mode was set")
	}
}

// rhythmValues returns the distinct output values of channel 8 or 9 in
// rhythm mode.
func rhythmValues(c *Chip, frames int, channel int) map[int]bool {
	values := map[int]bool{}
	for range frames {
		_, hhsd, tomtc := c.sampleRhythm(0)
		c.clock++
		v := hhsd
		if channel == 9 {
			v = tomtc
		}
		values[v] = true
	}
	return values
}

// The high hat, snare drum and top cymbal play fixed phases: their outputs
// at full level take only these magnitudes, measured on Nuked OPL3 with
// its output spread of a few steps (C: follows the die-modelled reference
// where the datasheet is silent; high hat 7816 to 7834 and 2576 to 2594,
// snare drum 8160 to 8178 and 16 to 34, top cymbal 5784 to 5802).
func TestRhythmAmplitudeClasses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bit     uint16
		channel int
		levels  []int
	}{
		{"HH", 0x01, 8, []int{7825, 2585}},
		{"SD", 0x08, 8, []int{8169, 25}},
		{"TC", 0x02, 9, []int{5793}},
	} {
		c := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x20 | tc.bit}})
		seen := map[int]bool{}
		for v := range rhythmValues(c, 20000, tc.channel) {
			ok := false
			for i, l := range tc.levels {
				if math.Abs(math.Abs(float64(v))-float64(l)) <= 10 {
					ok = true
					seen[i] = true
				}
			}
			if !ok {
				t.Errorf("%s: value %d is no measured level", tc.name, v)
			}
		}
		if len(seen) != len(tc.levels) {
			t.Errorf("%s: only %d of the levels %v occur", tc.name, len(seen), tc.levels)
		}
	}
}

// In rhythm mode a slot is keyed by its channel's KON or its rhythm bit,
// and clearing bit 5 releases slots keyed only by rhythm bits (W: in Nuked
// OPL3, MAME fmopl and AdLibEmu renders $B6 KON sounds the bass drum and a
// bass drum held by bit 4 releases when bit 5 is cleared).
func TestRhythmKeys(t *testing.T) {
	kon := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x20}, {0xb6, 0x2d}})
	bit := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x30}})
	a, _ := render(kon, 4000)
	b, _ := render(bit, 4000)
	if !equal(a, b) {
		t.Error("$B6 KON in rhythm mode does not sound as the bass drum")
	}
	held := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x30}})
	cleared := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x30}})
	render(held, 2000)
	render(cleared, 2000)
	cleared.Write(0xbd, 0x10)
	h := raw(held, 20000)
	c := raw(cleared, 20000)
	if d := dB(h[15000:]) - dB(c[15000:]); d < 20 {
		t.Errorf("clearing bit 5 leaves the bass drum within %.1f dB", d)
	}
}

// Rhythm slots have no feedback, and their phase passes through the slot's
// wave select (C: follows the die-modelled reference where the datasheet is
// silent; Nuked OPL3 renders with $C7 and $C8 feedback 7 and with wave
// select 1 to 3 on each rhythm slot match ours within 34 steps RMS).
func TestRhythmFeedbackAndWaveSelect(t *testing.T) {
	plain := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x2f}})
	fb := rhythmChip(YM3812, [][2]uint16{{0xc7, 0x0e}, {0xc8, 0x0e}, {0xbd, 0x2f}})
	a, _ := render(plain, 4000)
	b, _ := render(fb, 4000)
	if !equal(a, b) {
		t.Error("feedback changes the rhythm instruments")
	}
	half := rhythmChip(YM3812, [][2]uint16{{0xe0 + slotTC, 0x01}, {0xbd, 0x22}})
	for v := range rhythmValues(half, 20000, 9) {
		if v < 0 {
			t.Fatalf("top cymbal on wave select 1 has a negative value %d", v)
		}
	}
}

// The four chips share the rhythm core (C: follows the die-modelled
// reference where the datasheet is silent, applied to the YM3526 and Y8950
// as to the YM3812; S: the YMF262 keeps rhythm mode in
// both modes, datasheet 1994.11, page 15, BD).
func TestRhythmAllVariants(t *testing.T) {
	ref := rhythmChip(YM3812, [][2]uint16{{0xbd, 0x3f}})
	want, _ := render(ref, 4000)
	for _, v := range []Variant{YM3526, Y8950, YMF262} {
		c := rhythmChip(v, [][2]uint16{{0xbd, 0x3f}})
		if got, _ := render(c, 4000); !equal(got, want) {
			t.Errorf("%v: rhythm output differs from the YM3812", v)
		}
	}
	c := New(YMF262)
	writeAll(c, newOn)
	rhythmSetup(c)
	writeAll(c, [][2]uint16{{0xc6, 0x30}, {0xc7, 0x30}, {0xc8, 0x30}, {0xbd, 0x3f}})
	if got, _ := render(c, 4000); !equal(got, want) {
		t.Error("YMF262 with NEW = 1: rhythm output differs from the YM3812")
	}
}
