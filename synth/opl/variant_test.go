package opl

import "testing"

// renderNote plays one two-operator note on a fresh chip and returns the
// native output. test is written to $01 first; wave is written to both
// operators' wave select registers.
func renderNote(variant Variant, test, wave uint8, frames int) []float32 {
	c := New(variant)
	for _, w := range [][2]uint8{
		{0x01, test},
		{0x20, 0x01}, {0x23, 0x01}, // MULT 1
		{0x40, 0x10}, {0x43, 0x00}, // TL
		{0x60, 0xf0}, {0x63, 0xf0}, // AR 15, DR 0
		{0x80, 0x07}, {0x83, 0x07}, // SL 0, RR 7
		{0xe0, wave}, {0xe3, wave},
		{0xc0, 0x00},
		{0xa0, 0x98}, {0xb0, 0x31}, // key on, block 4
	} {
		c.Write(uint16(w[0]), w[1])
	}
	out := make([]float32, frames)
	for i := range out {
		out[i], _ = c.Sample()
	}
	return out
}

// The YM3526 and the Y8950 have no wave select register, so a write to
// $E0 to $F5 leaves every operator a sine, whatever $01 holds (S: YM3526
// datasheet, catalog LSI-2135260, page 7, register map without $E0 and
// with $01 as TEST only; Y8950 datasheet 1986.08, pages 1 and 6, FM part
// equivalent to the YM3526, and page 7, register map without $E0).
func TestYM3526HasNoWaveSelect(t *testing.T) {
	const frames = 2000
	sine := renderNote(YM3812, 0x20, 0, frames)
	for _, v := range []Variant{YM3526, Y8950} {
		for wave := uint8(1); wave < 4; wave++ {
			if got := renderNote(v, 0x20, wave, frames); !equal(got, sine) {
				t.Errorf("%v with wave select %d differs from a sine", v, wave)
			}
		}
	}
}

// On the YM3812, wave select applies only while $01 bit 5 is set; with the
// bit clear the chip is fully compatible with the YM3526 (S: YM3812
// application manual, page 9, 3-1-1 test, and page 20, 3-1-11 wave select).
func TestYM3812WaveSelectEnable(t *testing.T) {
	const frames = 2000
	sine := renderNote(YM3812, 0x20, 0, frames)
	for wave := uint8(1); wave < 4; wave++ {
		if got := renderNote(YM3812, 0x00, wave, frames); !equal(got, sine) {
			t.Errorf("wave select %d with $01 bit 5 clear differs from a sine", wave)
		}
		if got := renderNote(YM3812, 0x20, wave, frames); equal(got, sine) {
			t.Errorf("wave select %d with $01 bit 5 set renders a sine", wave)
		}
	}
}

func equal(a, b []float32) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}

// CSM speech synthesis is not emulated: $08 bit 7 is stored and ignored, so
// setting it leaves the output unchanged (C: CSM is out of scope).
func TestCSMBitIgnored(t *testing.T) {
	for _, v := range []Variant{YM3526, Y8950, YM3812, YMF262} {
		plain := New(v)
		csm := New(v)
		csm.Write(0x08, 0x80)
		if !csm.csm {
			t.Errorf("%v: CSM bit not stored", v)
		}
		for _, c := range []*Chip{plain, csm} {
			for _, w := range [][2]uint8{{0x60, 0xf0}, {0x63, 0xf0}, {0xa0, 0x98}, {0xb0, 0x31}} {
				c.Write(uint16(w[0]), w[1])
			}
		}
		for i := range 2000 {
			a, _ := plain.Sample()
			b, _ := csm.Sample()
			if a != b {
				t.Fatalf("%v: frame %d differs with CSM set", v, i)
			}
		}
	}
}

// The YMF262 with NEW = 0 behaves as these renders of the weighted
// references show (W: Nuked OPL3, ymfm, MAME ymf262 and AdLibEmu, rendered
// black-box from VGM register logs): wave select applies with
// $01 bit 5 clear, only wave select bits 0 and 1 count, and the $C0 output
// bits do not gate the channel.
func TestYMF262CompatibleMode(t *testing.T) {
	const frames = 2000
	sine := renderNote(YMF262, 0x00, 0, frames)
	if equal(renderNote(YMF262, 0x00, 1, frames), sine) {
		t.Error("wave select 1 with $01 bit 5 clear renders a sine")
	}
	if !equal(renderNote(YMF262, 0x20, 4, frames), sine) {
		t.Error("wave select 4 differs from wave select 0 with NEW = 0")
	}
	if !equal(renderNote(YMF262, 0x20, 6, frames), renderNote(YMF262, 0x20, 2, frames)) {
		t.Error("wave select 6 differs from wave select 2 with NEW = 0")
	}
	gated := New(YMF262)
	open := New(YMF262)
	for _, c := range []*Chip{gated, open} {
		for _, w := range [][2]uint8{{0x60, 0xf0}, {0x63, 0xf0}, {0xa0, 0x98}, {0xb0, 0x31}} {
			c.Write(uint16(w[0]), w[1])
		}
	}
	gated.Write(0xc0, 0x00)
	open.Write(0xc0, 0x30)
	for i := range frames {
		g, _ := gated.Sample()
		o, _ := open.Sample()
		if g != o || i == 1000 && g == 0 {
			t.Fatalf("frame %d: $C0 output bits change the output (%v, %v)", i, g, o)
		}
	}
}
