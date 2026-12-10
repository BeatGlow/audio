package opl

import (
	"math"
	"testing"
)

// The citations are to the Y8950 application manual (Yamaha, "Y8950
// (MSX-AUDIO) Application Manual").

// loadRAM stores data at start (in 4-byte units) through the register path
// of the manual's RAM-WRITE sequence (page 34, 3-7 (3) (a)).
func loadRAM(c *Chip, start uint16, data []byte) {
	stop := start + uint16(len(data)/4) - 1
	writeAll(c, [][2]uint16{
		{0x04, 0x00}, {0x04, 0x80}, {0x07, 0x60}, {0x08, 0x00},
		{0x09, start & 0xff}, {0x0a, start >> 8}, {0x0b, stop & 0xff}, {0x0c, stop >> 8},
	})
	for _, b := range data {
		c.Write(0x0f, b)
	}
	c.Write(0x07, 0x00)
}

// playRAM starts synthesis from memory with the manual's EXT.MEMORY to
// AUDIO sequence (page 32, 3-5 (4)), with EOS unmasked.
func playRAM(c *Chip, start, stop, deltaN uint16, eg uint8, repeat bool) {
	ctl := uint16(0x20)
	if repeat {
		ctl |= 0x10
	}
	writeAll(c, [][2]uint16{
		{0x04, 0x08}, {0x04, 0x80}, {0x07, ctl}, {0x08, 0x00},
		{0x09, start & 0xff}, {0x0a, start >> 8}, {0x0b, stop & 0xff}, {0x0c, stop >> 8},
		{0x10, deltaN & 0xff}, {0x11, deltaN >> 8}, {0x12, uint16(eg)}, {0x07, ctl | 0x80},
	})
}

// playCodes loads codes (two per byte, padded to a 4-byte unit) at
// address 0 and starts them with 16 native samples per code.
func playCodes(codes ...uint8) *Chip {
	data := make([]byte, (len(codes)+7)/8*4)
	for i, code := range codes {
		data[i/2] |= code << (4 * (1 - i%2))
	}
	c := New(Y8950)
	loadRAM(c, 0, data)
	playRAM(c, 0, uint16(len(data)/4-1), 0x1000, 0xff, false)
	return c
}

// decoded returns the decoded data X(1)..X(n) of the first n codes.
func decoded(c *Chip, n int) []int32 {
	x := make([]int32, n)
	for i := range x {
		x[i] = c.adpcm.value
		for range 16 {
			c.adpcm.sample()
		}
	}
	return x
}

// Each code adds (1-2*L4) * (L3 + L2/2 + L1/4 + 1/8) times the
// quantization width to the data (S: page 5, 1-4, expressions; page 4,
// Table I-1). Runs of code 7 widen the step; the increment of each code
// is compared with that of code 0, width/8, at the same width.
func TestADPCMCodeIncrement(t *testing.T) {
	ref := decoded(playCodes(7, 7, 7, 0), 4)
	unit := float64(ref[3]-ref[2]) * 8
	for code := uint8(0); code < 16; code++ {
		x := decoded(playCodes(7, 7, 7, code), 4)
		want := float64(1-2*int(code>>3)) * (float64(code>>2&1) + float64(code>>1&1)/2 + float64(code&1)/4 + 1.0/8)
		if got := float64(x[3]-x[2]) / unit; math.Abs(got-want) > 0.002 {
			t.Errorf("code %X: increment %.4f of the width, want %.4f", code, got, want)
		}
	}
}

// After each code the quantization width changes by the factor of Table
// I-2 (S: page 5, 1-4, Table I-2: 0.9 for codes 0 to 3, then 1.2, 1.6,
// 2.0 and 2.4). The table prints one decimal; our factors are 64ths that
// round to it (C, as the manual prints one decimal: MAME fmopl and ymfm
// agree on these 64ths, weight 3). A code 0 after code shows the new width
// as its increment, width/8.
func TestADPCMWidthFactor(t *testing.T) {
	table := [8]float64{0.9, 0.9, 0.9, 0.9, 1.2, 1.6, 2.0, 2.4}
	ref := decoded(playCodes(7, 7, 7, 0), 4)
	before := float64(ref[3] - ref[2])
	for code := uint8(0); code < 16; code++ {
		x := decoded(playCodes(7, 7, 7, code, 0), 5)
		after := float64(x[4] - x[3])
		if got := math.Round(after/before*10) / 10; got != table[code&7] {
			t.Errorf("code %X: width factor %.3f rounds to %.1f, want %.1f", code, after/before, got, table[code&7])
		}
	}
}

// The data is 16 bits (S: page 4, 1-4 (a) (2), PCM data times 256): a run
// of code 7 stops at 32767 and of code F at -32768 (U: that it saturates).
func TestADPCMSaturates(t *testing.T) {
	up := make([]uint8, 24)
	for i := range up {
		up[i] = 7
	}
	if x := decoded(playCodes(up...), 24); x[23] != 32767 {
		t.Errorf("code 7 run ends at %d, want 32767", x[23])
	}
	for i := range up {
		up[i] = 15
	}
	if x := decoded(playCodes(up...), 24); x[23] != -32768 {
		t.Errorf("code F run ends at %d, want -32768", x[23])
	}
}

// Delta-N is k*2^16 with k the synthesis rate over 50 kHz, the native rate
// (S: page 20, 3-1-12): one code is consumed per 65536/Delta-N samples.
// The manual's 16 kHz example is Delta-N 20972 (page 32, 3-5 (4)).
func TestADPCMDeltaNRate(t *testing.T) {
	for _, dn := range []uint16{20972, 0x1000, 0x8000, 0xffff} {
		c := New(Y8950)
		loadRAM(c, 0, make([]byte, 4096))
		playRAM(c, 0, 1023, dn, 0xff, false)
		const samples = 4000
		first := c.adpcm.nibble
		for range samples {
			c.Sample()
		}
		got := int(c.adpcm.nibble - first)
		want := samples * int(dn) / 65536
		if got != want {
			t.Errorf("Delta-N %d: %d codes in %d samples, want %d", dn, got, samples, want)
		}
	}
}

// Between two decoded values the output moves linearly with the fraction
// of the sampling interval (S: page 20, 3-1-12, VOICE expression), and it
// is VOICE * EG with EG-CTRL in 256 steps (S: page 20, 3-1-13).
func TestADPCMInterpolationAndLevel(t *testing.T) {
	for _, eg := range []uint8{0xff, 0x80, 0x01} {
		c := New(Y8950)
		loadRAM(c, 0, []byte{0x77, 0x77, 0x77, 0x77})
		playRAM(c, 0, 0, 0x1000, eg, false)
		ramp := make([]int32, 16)
		for i := range ramp {
			ramp[i] = c.adpcm.sample()
		}
		x1 := c.adpcm.prior
		for i, got := range ramp {
			// The first interval runs from 0 to X(1).
			want := (x1 * int32(i+1) / 16) * int32(eg) >> 11
			if d := got - want; d < -1 || d > 1 {
				t.Errorf("EG %d sample %d: %d, want %d", eg, i, got, want)
			}
		}
	}
}

// Start and stop addresses count 4-byte units, and the stop address names
// the last bit of its unit (S: page 18 and 19, 3-1-8 and 3-1-9, A0 to A4;
// page 33, 3-7 (1), "address-specification is performed in units of 32
// bits"). Synthesis plays every code from the start unit through the stop
// unit, sets EOS and stops (S: page 35, 3-9 D4).
func TestADPCMStartStopUnits(t *testing.T) {
	c := New(Y8950)
	data := make([]byte, 64)
	for i := range data {
		data[i] = byte(i)
	}
	loadRAM(c, 0, data)
	if got := c.adpcm.ram[17]; got != 17 {
		t.Fatalf("RAM byte 17 = %d after the register load, want 17", got)
	}
	playRAM(c, 3, 5, 0x1000, 0xff, false)
	if got := c.adpcm.nibble; got != 3*8+1 {
		t.Errorf("first code at nibble %d, want %d (byte 12)", got-1, 3*8)
	}
	codes := 0
	for range 2000 {
		if c.Status()&StatusEOS != 0 {
			break
		}
		prev := c.adpcm.nibble
		c.Sample()
		if c.adpcm.nibble != prev {
			codes++
		}
	}
	// 3 units of 4 bytes: 24 codes, the first decoded at the start.
	if codes != 23 {
		t.Errorf("%d codes after the first, want 23", codes)
	}
	if c.Status() != StatusEOS|StatusIRQ {
		t.Errorf("status %#02x at the end, want EOS and IRQ", c.Status())
	}
	if c.adpcm.playing {
		t.Error("synthesis still running after the stop address")
	}
}

// With REPEAT, synthesis starts again from the start address (S: page 16,
// 3-1-6 D4), and the decoder starts from rest as at the first pass (U:
// MAME fmopl and ymfm agree).
func TestADPCMRepeat(t *testing.T) {
	c := New(Y8950)
	loadRAM(c, 0, []byte{0x11, 0x11, 0x11, 0x11})
	playRAM(c, 0, 0, 0x1000, 0xff, true)
	first := make([]int32, 8*16)
	for i := range first {
		first[i] = c.adpcm.value
		c.adpcm.sample()
	}
	for i := range first {
		if v := c.adpcm.value; v != first[i] {
			t.Fatalf("second pass sample %d: data %d, want %d", i, v, first[i])
		}
		c.adpcm.sample()
	}
	if !c.adpcm.playing {
		t.Error("repeat stopped")
	}
}

// Writing $07 with START clear ends synthesis, and so does RESET (S: page
// 16, 3-1-6, D0 and D7); $A0 during repeat only releases REPEAT (S: page
// 32, 3-5 (4)).
func TestADPCMStopAndRelease(t *testing.T) {
	c := New(Y8950)
	loadRAM(c, 0, []byte{0x11, 0x11, 0x11, 0x11})
	playRAM(c, 0, 0, 0x1000, 0xff, true)
	for range 40 {
		c.Sample()
	}
	at := c.adpcm.nibble
	c.Write(0x07, 0xa0)
	if c.adpcm.nibble != at || !c.adpcm.playing {
		t.Error("$A0 restarted or stopped synthesis")
	}
	c.Write(0x07, 0xa1)
	if c.adpcm.playing {
		t.Error("RESET did not stop synthesis")
	}
	playRAM(c, 0, 0, 0x1000, 0xff, false)
	c.Write(0x07, 0x20)
	if c.adpcm.playing {
		t.Error("clearing START did not stop synthesis")
	}
}

// EOS and BUF RDY are masked at initialization, a mask holds its flag at
// 0, RST clears the flags, and IRQ is set while either is (S: page 15,
// 3-1-3; page 35, 3-9). A memory write sets BUF RDY at its end and EOS
// past the stop address (S: page 34, 3-7 (3) (a); page 35, 3-9).
func TestADPCMFlags(t *testing.T) {
	c := New(Y8950)
	writeAll(c, [][2]uint16{{0x07, 0x60}, {0x09, 0}, {0x0a, 0}, {0x0b, 0}, {0x0c, 0}})
	for range 5 {
		c.Write(0x0f, 0x12)
	}
	if s := c.Status(); s != 0 {
		t.Errorf("status %#02x with the flags masked at initialization, want 0", s)
	}
	writeAll(c, [][2]uint16{{0x04, 0x00}, {0x09, 0}})
	c.Write(0x0f, 0x34)
	if s := c.Status(); s != StatusBufRdy|StatusIRQ {
		t.Errorf("status %#02x after a write, want BUF RDY and IRQ", s)
	}
	for range 3 {
		c.Write(0x0f, 0x34)
	}
	if s := c.Status(); s&StatusEOS == 0 {
		t.Errorf("status %#02x after the last byte, want EOS", s)
	}
	c.Write(0x04, 0x80)
	if s := c.Status(); s != 0 {
		t.Errorf("status %#02x after RST, want 0", s)
	}
}

// Only the Y8950 has the ADPCM registers (S: Y8950 datasheet 1986.08,
// page 7, register map; the YM3526, YM3812 and YMF262 maps have none at
// $07 and $09 to $12): elsewhere they change nothing and the status has no
// ADPCM bits (bits 0, 3 and 4). On the Y8950 an idle ADPCM unit leaves the FM output as on
// the YM3526 (S: Y8950 datasheet, page 6, FM part equivalent).
func TestADPCMOnlyY8950(t *testing.T) {
	for _, v := range []Variant{YM3526, YM3812, YMF262} {
		c := New(v)
		loadRAM(c, 0, []byte{0x77, 0x77, 0x77, 0x77})
		playRAM(c, 0, 0, 0x8000, 0xff, false)
		if s, _ := render(c, 200); rms(s) != 0 || c.Status()&(StatusPCMBusy|StatusBufRdy|StatusEOS|StatusIRQ) != 0 {
			t.Errorf("%v: ADPCM registers sound or set status", v)
		}
	}
	if !equal(renderNote(Y8950, 0, 0, 2000), renderNote(YM3526, 0, 0, 2000)) {
		t.Error("Y8950 FM output differs from the YM3526")
	}
}
