package opl

import (
	"math"
	"testing"
)

// noteWrites keys a sustained two-operator note on channel ch (0 to 17) of
// a YMF262: channels 9 to 17 are in register array 1 (A1 high).
func noteWrites(ch int, c0 uint8) [][2]uint16 {
	base, n := uint16(0), ch
	if ch >= 9 {
		base, n = 0x100, ch-9
	}
	m := base + uint16(n/3*8+n%3)
	return [][2]uint16{
		{0x20 + m, 0x21}, {0x23 + m, 0x21},
		{0x40 + m, 0x10}, {0x43 + m, 0x00},
		{0x60 + m, 0xf0}, {0x63 + m, 0xf0},
		{0x80 + m, 0x0f}, {0x83 + m, 0x0f},
		{0xc0 + base + uint16(n), uint16(c0)},
		{0xa0 + base + uint16(n), 0x41},
		{0xb0 + base + uint16(n), 0x32},
	}
}

func writeAll(c *Chip, writes ...[][2]uint16) {
	for _, ws := range writes {
		for _, w := range ws {
			c.Write(w[0], uint8(w[1]))
		}
	}
}

func render(c *Chip, frames int) (left, right []float32) {
	left, right = make([]float32, frames), make([]float32, frames)
	for i := range left {
		left[i], right[i] = c.Sample()
	}
	return left, right
}

var newOn = [][2]uint16{{0x105, 0x01}}

// With NEW set, register array 1 holds nine more channels whose slot and
// channel registers sit at the same offsets as in array 0 (S: YMF262
// datasheet 1994.11, page 1, 18 melody sounds; page 6, register map; page
// 7, FM signal source organization). A note on channel 10 to 18 therefore
// sounds as the same note on channel 1 to 9, and both together sound twice
// as loud.
func TestYMF262RegisterArray1(t *testing.T) {
	const frames = 2000
	for ch := 9; ch < 18; ch++ {
		low := New(YMF262)
		high := New(YMF262)
		both := New(YMF262)
		writeAll(low, newOn, noteWrites(ch-9, 0x30))
		writeAll(high, newOn, noteWrites(ch, 0x30))
		writeAll(both, newOn, noteWrites(ch-9, 0x30), noteWrites(ch, 0x30))
		l, _ := render(low, frames)
		h, _ := render(high, frames)
		b, _ := render(both, frames)
		if !equal(l, h) || h[frames/2] == 0 {
			t.Errorf("channel %d differs from channel %d or is silent", ch+1, ch-8)
		}
		for i := range b {
			if math.Abs(float64(b[i]-2*l[i])) > 1e-6 {
				t.Errorf("channels %d and %d together: frame %d is %v, want %v", ch-8, ch+1, i, b[i], 2*l[i])
				break
			}
		}
	}
}

// With NEW clear, data written to register array 1 goes to array 0 (W: in
// Nuked OPL3, ymfm and MAME ymf262 renders a $1A0 write changes channel 1's
// pitch and a $1B0 write keys it off; AdLibEmu, weight 0, drops the
// writes).
// A note written to channel 10 then sounds as one on channel 1, and a key
// off written to $1B0 silences channel 1.
func TestYMF262Array1AliasesWithoutNew(t *testing.T) {
	low := New(YMF262)
	high := New(YMF262)
	writeAll(low, noteWrites(0, 0x30))
	writeAll(high, noteWrites(9, 0x30))
	a, _ := render(low, 2000)
	b, _ := render(high, 2000)
	if !equal(a, b) || b[1000] == 0 {
		t.Error("array 1 note without NEW differs from the same note on channel 1")
	}
	off := New(YMF262)
	writeAll(off, noteWrites(0, 0x30), [][2]uint16{{0x1b0, 0x12}})
	render(off, 4000)
	if l, _ := render(off, 1000); rms(l) > 1e-4 {
		t.Errorf("channel 1 after $1B0 key off: RMS %v", rms(l))
	}
}

// Clearing NEW leaves a channel of register array 1 sounding (W: Nuked
// OPL3, ymfm and MAME ymf262 renders keep channel 10 at -21.1 dBFS after
// $105 = 0; AdLibEmu, weight 0, mutes it).
func TestYMF262NewClearedKeepsArray1(t *testing.T) {
	c := New(YMF262)
	writeAll(c, newOn, noteWrites(9, 0x30))
	render(c, 1000)
	c.Write(0x105, 0)
	l, _ := render(c, 1000)
	if rms(l) < 0.05 {
		t.Errorf("channel 10 after NEW cleared: RMS %v, want it sounding", rms(l))
	}
}

// Register array 1 has no $BD: writing DAM there leaves a tremolo tone
// unchanged (S: YMF262 datasheet 1994.11, page 6, register map; W: Nuked
// OPL3, ymfm, MAME ymf262 and AdLibEmu renders of a $1BD DAM write match
// the tone without it).
func TestYMF262Array1HasNoBD(t *testing.T) {
	tone := noteWrites(0, 0x30)
	tone[1][1] |= 0x80 // carrier AM
	plain := New(YMF262)
	high := New(YMF262)
	writeAll(plain, newOn, tone)
	writeAll(high, newOn, tone, [][2]uint16{{0x1bd, 0xc0}})
	a, _ := render(plain, 20000)
	b, _ := render(high, 20000)
	if !equal(a, b) {
		t.Error("$1BD changes the output")
	}
}

func rms(x []float32) float64 {
	s := 0.0
	for _, v := range x {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(max(len(x), 1)))
}

// raw undoes the DC filter of Sample, giving the chip's mix scaled by
// 1/32768, so levels compare with references that have no such filter.
func raw(c *Chip, frames int) []float64 {
	out := make([]float64, frames)
	var f float32
	d := c.filterDecay
	for i := range out {
		l, _ := c.Sample()
		x := l/d + f
		f = x*(1-d) + f*d
		out[i] = float64(x)
	}
	return out
}

func dB(x []float64) float64 {
	s := 0.0
	for _, v := range x {
		s += v * v
	}
	return 10 * math.Log10(s/float64(len(x)))
}

// waveNote is noteWrites for channel 1 with the modulator silenced (TL 63)
// and the carrier on wave select w.
func waveNote(w uint8) [][2]uint16 {
	return append(noteWrites(0, 0x30), [2]uint16{0x40, 0x3f}, [2]uint16{0xe3, uint16(w)})
}

// The YMF262 waveforms 4 to 7 have the shapes of the datasheet figure (S:
// YMF262 datasheet 1994.11, page 14, WS): 4 is a sine at twice the
// frequency over the first half of the cycle and silent over the second,
// 5 is its absolute value, 6 a square wave and 7 a derived square wave
// whose magnitude falls from full at the start of each half towards zero.
func TestYMF262WaveformShapes(t *testing.T) {
	type point struct {
		phase    int
		silent   bool
		negative bool
	}
	for _, tc := range []struct {
		waveform int
		points   []point
	}{
		{4, []point{{0x40, false, false}, {0x140, false, true}, {0x240, true, false}, {0x340, true, false}}},
		{5, []point{{0x40, false, false}, {0x140, false, false}, {0x240, true, false}, {0x340, true, false}}},
		{6, []point{{0x40, false, false}, {0x140, false, false}, {0x240, false, true}, {0x340, false, true}}},
		{7, []point{{0x40, false, false}, {0x140, false, false}, {0x240, false, true}, {0x340, false, true}}},
	} {
		for _, p := range tc.points {
			log, negative := opl3Wave(tc.waveform, p.phase)
			if silent := log >= 0x1000; silent != p.silent || negative != p.negative {
				t.Errorf("waveform %d at phase %#x: silent %v negative %v, want %v %v", tc.waveform, p.phase, silent, negative, p.silent, p.negative)
			}
		}
	}
	// 6 holds full level; 7 falls over each half and peaks at its edges.
	for phase := range 1024 {
		if log, _ := opl3Wave(6, phase); log != 0 {
			t.Fatalf("waveform 6 at phase %#x: attenuation %d, want 0", phase, log)
		}
		log, _ := opl3Wave(7, phase)
		next, _ := opl3Wave(7, phase+1)
		if half := phase & 0x200; phase&0x1ff != 0x1ff && (half == 0 && next <= log || half != 0 && next >= log) {
			t.Fatalf("waveform 7 at phase %#x: attenuation %d then %d", phase, log, next)
		}
	}
	if log, _ := opl3Wave(7, 0); log != 0 {
		t.Errorf("waveform 7 starts at attenuation %d, want 0", log)
	}
}

// The levels of the eight waveforms relative to waveform 0, for a carrier
// at TL 0 (W: Nuked OPL3, MAME ymf262 and AdLibEmu at -21.1, -24.1, -21.1,
// -24.1, -24.1, -24.1, -18.1 and -31.8 to -31.9 dBFS, ymfm 16.1 dB louder
// throughout).
func TestYMF262WaveformLevels(t *testing.T) {
	want := []float64{0, -3, 0, -3, -3, -3, 3, -10.75}
	var ref float64
	for w := range uint8(8) {
		c := New(YMF262)
		writeAll(c, newOn, waveNote(w))
		got := dB(raw(c, 20000)[2000:])
		if w == 0 {
			ref = got
		}
		if d := got - ref; math.Abs(d-want[w]) > 0.2 {
			t.Errorf("waveform %d: %.2f dB against waveform 0, want %.2f", w, d, want[w])
		}
	}
}

// With NEW clear the YMF262 keeps only wave select bits 0 and 1, and a
// wave select written then stays so when NEW is set later; one written with
// NEW set stays when NEW is cleared (C: follows the die-modelled reference
// where the datasheet is silent; Nuked OPL3 renders a sine, h1 -0 dB, after
// NEW is set over wave select 4, and the square, h1 -1 h3 -10 dB, after NEW
// is cleared over wave select 6; MAME ymf262 and AdLibEmu agree, ymfm
// applies the current NEW).
func TestYMF262WaveSelectLatchedAtWrite(t *testing.T) {
	sine := New(YMF262)
	writeAll(sine, waveNote(0), newOn)
	late := New(YMF262)
	writeAll(late, waveNote(4), newOn)
	a, _ := render(sine, 2000)
	b, _ := render(late, 2000)
	if !equal(a, b) {
		t.Error("wave select 4 written with NEW clear is not a sine after NEW is set")
	}
	square := New(YMF262)
	writeAll(square, newOn, waveNote(6))
	kept := New(YMF262)
	writeAll(kept, newOn, waveNote(6), [][2]uint16{{0x105, 0}})
	a, _ = render(square, 2000)
	b, _ = render(kept, 2000)
	if !equal(a, b) {
		t.Error("wave select 6 changes when NEW is cleared")
	}
}

// quadWrites sets up channels 1 and 4 for a four-operator note with NEW
// set: tl gives the total level of OP1 to OP4, cnt is CNT($C0) << 1 |
// CNT($C3), and $B0 keys the note.
func quadWrites(tl [4]uint8, cnt uint8) [][2]uint16 {
	slots := [4]uint16{0x00, 0x03, 0x08, 0x0b}
	w := [][2]uint16{{0x105, 1}, {0x104, 0x01}}
	for i, s := range slots {
		w = append(w,
			[2]uint16{0x20 + s, uint16(0x20 | (i + 1))},
			[2]uint16{0x40 + s, uint16(tl[i])},
			[2]uint16{0x60 + s, 0xf0},
			[2]uint16{0x80 + s, 0x0f})
	}
	return append(w,
		[2]uint16{0xc0, uint16(0x30 | 0x04 | cnt>>1)},
		[2]uint16{0xc3, uint16(0x30 | cnt&1)},
		[2]uint16{0xa0, 0x41}, [2]uint16{0xb0, 0x32})
}

// In a four-operator channel the operators that reach the output are OP4
// for CNT 0,0; OP2 and OP4 for 0,1; OP1 and OP4 for 1,0; OP1, OP3 and OP4
// for 1,1 (S: YMF262 datasheet 1994.11, page 13). With one operator at TL 0
// and the rest at TL 63, the note is loud exactly when that operator is an
// output.
func TestYMF262FourOperatorOutputs(t *testing.T) {
	outputs := [4][4]bool{
		{false, false, false, true},
		{false, true, false, true},
		{true, false, false, true},
		{true, false, true, true},
	}
	for cnt := range uint8(4) {
		for op := range 4 {
			tl := [4]uint8{63, 63, 63, 63}
			tl[op] = 0
			c := New(YMF262)
			writeAll(c, quadWrites(tl, cnt))
			level := dB(raw(c, 10000)[1000:])
			if loud := level > -30; loud != outputs[cnt][op] {
				t.Errorf("CNT %02b, OP%d alone at TL 0: %.1f dBFS, output %v", cnt, op+1, level, outputs[cnt][op])
			}
		}
	}
}

// CNT 0,1 is OP1 into OP2 plus OP3 into OP4 (S: YMF262 datasheet 1994.11,
// page 13), so it sounds as two two-operator FM channels at the first
// channel's frequency, with feedback on OP1 only (page 12, FB: slot 1).
// CNT 0,0 chains OP3 into OP4 at the end of the series, so with OP1 and
// OP2 silent it sounds as that two-operator pair.
func TestYMF262FourOperatorChains(t *testing.T) {
	const frames = 4000
	quad := New(YMF262)
	writeAll(quad, quadWrites([4]uint8{8, 0, 4, 0}, 1), [][2]uint16{{0xc3, 0x30 | 0x0e | 1}})
	pair := New(YMF262)
	writeAll(pair, newOn, [][2]uint16{
		{0x20, 0x21}, {0x23, 0x22}, {0x28, 0x23}, {0x2b, 0x24},
		{0x40, 8}, {0x43, 0}, {0x48, 4}, {0x4b, 0},
		{0x60, 0xf0}, {0x63, 0xf0}, {0x68, 0xf0}, {0x6b, 0xf0},
		{0x80, 0x0f}, {0x83, 0x0f}, {0x88, 0x0f}, {0x8b, 0x0f},
		{0xc0, 0x34}, {0xc3, 0x30},
		{0xa0, 0x41}, {0xa3, 0x41}, {0xb0, 0x32}, {0xb3, 0x32},
	})
	a, _ := render(quad, frames)
	b, _ := render(pair, frames)
	if !equal(a, b) {
		t.Error("CNT 0,1 differs from two FM channels")
	}
	// OP1 and OP2 at attack rate 0 never leave full attenuation, and OP2 on
	// the half sine outputs 0 rather than -1 over the negative half.
	serial := New(YMF262)
	w := quadWrites([4]uint8{63, 63, 8, 0}, 0)
	w = append(w[:len(w)-2:len(w)-2], [2]uint16{0x60, 0}, [2]uint16{0x63, 0}, [2]uint16{0xe3, 1}, w[len(w)-2], w[len(w)-1])
	writeAll(serial, w)
	tail := New(YMF262)
	writeAll(tail, newOn, [][2]uint16{
		{0x20, 0x23}, {0x23, 0x24}, {0x40, 8}, {0x43, 0},
		{0x60, 0xf0}, {0x63, 0xf0}, {0x80, 0x0f}, {0x83, 0x0f},
		{0xc0, 0x30}, {0xa0, 0x41}, {0xb0, 0x32},
	})
	a, _ = render(serial, frames)
	b, _ = render(tail, frames)
	if !equal(a, b) || b[frames/2] == 0 {
		t.Error("CNT 0,0 with OP1 and OP2 silent differs from OP3 into OP4")
	}
}

// The first channel's F-number, block and KON drive all four operators;
// the second channel's $A3, $B3 and feedback bits do not (S: YMF262
// datasheet 1994.11, page 7, A0 to A2, B0 to B2; page 13, feedback on OP1
// only; W: Nuked OPL3, ymfm, MAME ymf262 and AdLibEmu renders ignore the
// second channel's registers, and release the note when $B0 keys off while
// $B3 holds KON).
func TestYMF262FourOperatorFirstChannelControls(t *testing.T) {
	const frames = 4000
	plain := New(YMF262)
	writeAll(plain, quadWrites([4]uint8{8, 12, 16 | 0x80, 20 | 0x40}, 1))
	extra := New(YMF262)
	writeAll(extra, quadWrites([4]uint8{8, 12, 16 | 0x80, 20 | 0x40}, 1),
		[][2]uint16{{0xc3, 0x30 | 0x0e | 1}, {0xa3, 0xff}, {0xb3, 0x3f}})
	a, _ := render(plain, frames)
	b, _ := render(extra, frames)
	if !equal(a, b) {
		t.Error("the second channel's registers change the note")
	}
	held := New(YMF262)
	writeAll(held, quadWrites([4]uint8{8, 12, 16, 20}, 1), [][2]uint16{{0x83, 0x0f}, {0x8b, 0x0f}, {0xb3, 0x32}})
	render(held, 1000)
	held.Write(0xb0, 0x12)
	render(held, 2000)
	if l, _ := render(held, 1000); rms(l) > 1e-4 {
		t.Errorf("note sounds after $B0 key off with $B3 KON held: RMS %v", rms(l))
	}
}

// A four-operator channel stays one when NEW is cleared (W: Nuked OPL3,
// ymfm, MAME ymf262 and AdLibEmu render it as without $105 = 0 written
// while it sounds).
func TestYMF262FourOperatorKeptWithoutNew(t *testing.T) {
	keep := New(YMF262)
	clear := New(YMF262)
	writeAll(keep, quadWrites([4]uint8{8, 12, 16, 20}, 1))
	writeAll(clear, quadWrites([4]uint8{8, 12, 16, 20}, 1), [][2]uint16{{0x105, 0}})
	a, _ := render(keep, 4000)
	b, _ := render(clear, 4000)
	if !equal(a, b) {
		t.Error("clearing NEW changes a four-operator note")
	}
}

// With NEW set, output bit A sends a channel to the left side and B to the
// right (S: YMF262 datasheet 1994.11, page 14, CHA to CHD, data is output
// to the selected channels; W: A is left and B right in Nuked OPL3, ymfm
// and MAME ymf262 renders). A channel with no output bit is silent.
func TestYMF262OutputBits(t *testing.T) {
	for _, ch := range []int{0, 9} {
		for _, tc := range []struct {
			c0          uint8
			left, right bool
		}{
			{0x10, true, false},
			{0x20, false, true},
			{0x30, true, true},
			{0x00, false, false},
		} {
			c := New(YMF262)
			writeAll(c, newOn, noteWrites(ch, tc.c0))
			l, r := render(c, 2000)
			if left, right := rms(l) > 0.01, rms(r) > 0.01; left != tc.left || right != tc.right {
				t.Errorf("channel %d, $C0 bits %#x: left %v right %v, want %v %v", ch+1, tc.c0, left, right, tc.left, tc.right)
			}
		}
	}
}

// Output bits keep the NEW state of their write: written with NEW clear
// they send the channel to both sides after NEW is set, and written with
// NEW set they stay after NEW is cleared (C: follows the die-modelled
// reference where the datasheet is silent; Nuked OPL3 renders -21.1 dBFS on
// both sides after NEW is set over $C0 = $10, and the right side at -240
// dBFS after NEW is cleared; MAME ymf262 agrees, ymfm and AdLibEmu apply the
// current NEW).
func TestYMF262OutputBitsLatchedAtWrite(t *testing.T) {
	early := New(YMF262)
	writeAll(early, noteWrites(0, 0x10), newOn)
	if l, r := render(early, 2000); rms(l) < 0.01 || rms(r) < 0.01 {
		t.Error("$C0 written with NEW clear does not reach both sides once NEW is set")
	}
	late := New(YMF262)
	writeAll(late, newOn, noteWrites(0, 0x10), [][2]uint16{{0x105, 0}})
	if l, r := render(late, 2000); rms(l) < 0.01 || rms(r) > 0.01 {
		t.Error("$C0 written with NEW set changes when NEW is cleared")
	}
}

// A four-operator channel takes the output bits of its second channel (C:
// follows the die-modelled reference where the datasheet is silent; with
// $C0 = A and $C3 = B Nuked OPL3 renders the right side at -29.2 dBFS and
// the left at -240 dBFS; AdLibEmu agrees, ymfm takes the first channel's
// bits and MAME ymf262 splits the operators).
func TestYMF262FourOperatorOutputBits(t *testing.T) {
	c := New(YMF262)
	writeAll(c, quadWrites([4]uint8{8, 12, 16, 20}, 1), [][2]uint16{{0xc0, 0x10 | 0x04}, {0xc3, 0x20 | 1}})
	if l, r := render(c, 2000); rms(l) > 0.001 || rms(r) < 0.01 {
		t.Errorf("$C0 A, $C3 B: left RMS %v, right RMS %v, want right only", rms(l), rms(r))
	}
}

// Output bits C and D alone leave a channel silent in the stereo output (C:
// follows the die-modelled reference where the datasheet is silent; Nuked
// OPL3 renders $C0 = $40 and $80 at -240 dBFS on both sides).
func TestYMF262OutputsCAndDSilent(t *testing.T) {
	for _, c0 := range []uint8{0x40, 0x80, 0xc0} {
		c := New(YMF262)
		writeAll(c, newOn, noteWrites(0, c0))
		if l, r := render(c, 2000); rms(l) != 0 || rms(r) != 0 {
			t.Errorf("$C0 bits %#x: left RMS %v, right RMS %v, want silence", c0, rms(l), rms(r))
		}
	}
}

// toneLevel is the level in dB of the component at f Hz in x, sampled at
// the chip rate, relative to the RMS of x.
func toneLevel(x []float64, f float64) float64 {
	var re, im float64
	w := 2 * math.Pi * f / RateHz
	for i, v := range x {
		re += v * math.Cos(w*float64(i))
		im -= v * math.Sin(w*float64(i))
	}
	return 20*math.Log10(math.Hypot(re, im)*math.Sqrt2/float64(len(x))) - dB(x)
}

// When $104 splits a sounding four-operator channel, the second channel's
// operators keep sounding at the first channel's pitch until its own
// F-number and block are written (C: follows the die-modelled reference
// where the datasheet is silent; with OP3 at MULT 3 and OP4 at MULT 4
// added, Nuked OPL3 renders harmonics 3 and 4 of the first channel's pitch
// at -2 and -5 dB after the split, and harmonics 6 and 8 once $A3 and $B3
// set the same F-number one block up).
func TestYMF262SplitKeepsPitch(t *testing.T) {
	const f0 = 577 * RateHz / 65536 // F-number 0x241, block 4
	c := New(YMF262)
	writeAll(c, quadWrites([4]uint8{63, 63, 16, 20}, 1))
	raw(c, 5000)
	c.Write(0x104, 0)
	x := raw(c, 9944)
	if l := dB(x); l < -45 {
		t.Fatalf("second channel after split: %.1f dBFS, want it sounding", l)
	}
	if h3 := toneLevel(x, 3*f0); h3 < -6 {
		t.Errorf("after split: harmonic 3 of the first channel's pitch at %.1f dB, want above -6", h3)
	}
	writeAll(c, [][2]uint16{{0xa3, 0x41}, {0xb3, 0x36}})
	x = raw(c, 9944)
	if h6 := toneLevel(x, 6*f0); h6 < -6 {
		t.Errorf("after $A3/$B3 one block up: harmonic 6 at %.1f dB, want above -6", h6)
	}
}
