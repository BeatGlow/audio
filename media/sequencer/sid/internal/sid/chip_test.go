package sid

import (
	"math/rand"
	"testing"
)

// Register addresses of voice v (0 to 2).
func reg(v, r int) byte { return byte(v*voiceRegs + r) }

const (
	rFreqLo = iota
	rFreqHi
	rPwLo
	rPwHi
	rCtrl
	rAD
	rSR
)

func setFreq(c *Chip, v int, f uint16, cycle uint64) {
	c.Write(reg(v, rFreqLo), byte(f), cycle)
	c.Write(reg(v, rFreqHi), byte(f>>8), cycle)
}

// clean returns a chip whose oscillators and noise registers sit at zero
// and at the all-ones-but-bit-0 pattern, the state the test bit leaves
// them in. After reset the accumulators hold 0x555555 (see TestResetState).
func clean(m Model) *Chip {
	c := New(m)
	for i := range c.v {
		v := &c.v[i]
		v.acc, v.prev, v.prev2, v.sawReg, v.triReg = 0, 0, 0, 0, 0
		v.env.level, v.env.hold, v.env.rate = 0, true, 0
	}
	return c
}

func osc3(c *Chip, cycle uint64) byte { return c.Read(regOsc3, cycle) }

func TestSawtoothOSC3(t *testing.T) {
	for _, f := range []uint16{0x0001, 0x0123, 0x1000, 0x7fff, 0xffff} {
		c := clean(Model6581)
		setFreq(c, 2, f, 0)
		c.Write(reg(2, rCtrl), 0x20, 0)
		for _, n := range []uint64{1, 2, 100, 5000, 70000, 70001, 1000000} {
			want := byte(((n * uint64(f)) & 0xffffff) >> 16)
			if got := osc3(c, n); got != want {
				t.Errorf("f=%04x n=%d: OSC3=%02x, want %02x", f, n, got, want)
			}
		}
	}
}

func TestTriangleOSC3(t *testing.T) {
	c := clean(Model8580)
	setFreq(c, 2, 0x1000, 0)
	c.Write(reg(2, rCtrl), 0x10, 0)
	// acc = n*$1000. Rising half: 11 bits of the accumulator shifted up.
	tests := []struct {
		n    uint64
		want byte
	}{
		{0x100, 0x20}, // acc $100000 -> $200 -> $20
		{0x400, 0x80}, // acc $400000 -> $800
		{0x7ff, 0xff}, // acc $7ff000 -> $ffe
		{0x800, 0xff}, // msb set, inverted: $800^$fff=$7ff -> $ffe
		{0xc00, 0x7f}, // acc $c00000 -> $3ff -> $7fe
		{0xfff, 0x00}, // acc $fff000 -> $000
	}
	for _, tc := range tests {
		// The 8580 outputs are registered: the value after n clocks is
		// the waveform of the accumulator after n-1 clocks.
		if got := osc3(c, tc.n+1); got != tc.want {
			t.Errorf("n=%#x: OSC3=%02x, want %02x", tc.n, got, tc.want)
		}
	}
}

func TestPulseOSC3(t *testing.T) {
	c := clean(Model6581)
	setFreq(c, 2, 0x1000, 0)
	c.Write(reg(2, rPwLo), 0x00, 0)
	c.Write(reg(2, rPwHi), 0x08, 0) // width $800
	c.Write(reg(2, rCtrl), 0x40, 0)
	// The comparator output is registered: one clock behind the accumulator.
	if got := osc3(c, 0x800); got != 0 {
		t.Errorf("below width: %02x", got)
	}
	if got := osc3(c, 0x801); got != 0xff {
		t.Errorf("at width: %02x", got)
	}
	// Only the low 4 bits of the high width register count.
	c.Write(reg(2, rPwHi), 0xf8, 0x801)
	if got := osc3(c, 0x802); got != 0xff {
		t.Errorf("width high nibble not masked: %02x", got)
	}
}

func TestNoiseOSC3(t *testing.T) {
	c := clean(Model6581)
	setFreq(c, 2, 0x4000, 0) // bit 19 rises at cycles 32, 96, 160, ...
	c.Write(reg(2, rCtrl), 0x80, 0)
	// The register resets to $7ffffe: output bit 0 (value $10 of the
	// 12-bit word) is clear.
	if got := osc3(c, 1); got != 0xfe {
		t.Errorf("after reset: %02x, want fe", got)
	}
	// The register shifts two clocks after the clock bit rises.
	c.ClockTo(33)
	if c.LFSR(2) != lfsrReset {
		t.Errorf("shifted before the pipeline delay: %x", c.LFSR(2))
	}
	c.ClockTo(34)
	if want := lfsrNext(lfsrReset); c.LFSR(2) != want {
		t.Errorf("lfsr=%x, want %x", c.LFSR(2), want)
	}
}

func TestNoiseClockedWithoutSelect(t *testing.T) {
	c := New(Model6581)
	setFreq(c, 0, 0x4000, 0)
	c.Write(reg(0, rCtrl), 0x20, 0) // sawtooth only
	c.ClockTo(32 + 64*4)            // five edges
	want := uint32(lfsrReset)
	for i := 0; i < 5; i++ {
		want = lfsrNext(want)
	}
	if c.LFSR(0) != want {
		t.Errorf("lfsr=%x, want %x", c.LFSR(0), want)
	}
}

func TestLFSRPeriod(t *testing.T) {
	s := uint32(lfsrReset)
	n := 0
	for {
		s = lfsrNext(s)
		n++
		if s == lfsrReset {
			break
		}
		if n > 1<<24 {
			t.Fatal("no period")
		}
	}
	if n != 1<<23-1 {
		t.Errorf("period %d, want %d", n, 1<<23-1)
	}
}

func TestNoiseOutputBits(t *testing.T) {
	for k, tap := range noiseTaps {
		got := noiseOut(1 << tap)
		if want := uint16(1) << (11 - uint(k)); got != want {
			t.Errorf("tap %d: %03x, want %03x", tap, got, want)
		}
	}
	if got := noiseOut(0x7fffff &^ (1<<20 | 1<<18 | 1<<14 | 1<<11 | 1<<9 | 1<<5 | 1<<2 | 1)); got != 0 {
		t.Errorf("non-tap bits leak into output: %03x", got)
	}
}

func TestNoiseWriteBack(t *testing.T) {
	// Noise + sawtooth. Voice acc stays 0 here, so the sawtooth is 0 and
	// every tap bit is pulled low. The AND pulls the register in the cycle
	// itself. The fitted combiner samples the output first and pulls the
	// register at the start of the next cycle.
	var taps uint32
	for _, t := range noiseTaps {
		taps |= 1 << t
	}
	for _, k := range []struct {
		comb   Combiner
		cycles uint64
	}{{CombineAND, 1}, {nil, 2}} {
		c := clean(Model6581)
		c.SetCombiner(k.comb)
		c.Write(reg(1, rCtrl), 0xa0, 0)
		c.ClockTo(k.cycles)
		if got := c.LFSR(1); got != lfsrReset&^taps {
			t.Errorf("lfsr=%x, want %x", got, lfsrReset&^taps)
		}
	}
	// Noise alone does not write back.
	c2 := clean(Model6581)
	c2.Write(reg(1, rCtrl), 0x80, 0)
	c2.ClockTo(100)
	if c2.LFSR(1) != lfsrReset {
		t.Errorf("noise alone changed lfsr: %x", c2.LFSR(1))
	}
}

func TestTestBit(t *testing.T) {
	c := clean(Model6581)
	setFreq(c, 2, 0x1234, 0)
	c.Write(reg(2, rCtrl), 0x20, 0)
	c.ClockTo(1000)
	if c.Phase(2) == 0 {
		t.Fatal("accumulator did not run")
	}
	c.Write(reg(2, rCtrl), 0x28, 1000) // test set
	if c.Phase(2) == 0 {
		t.Errorf("the write itself cleared the accumulator")
	}
	c.ClockTo(1001)
	if c.Phase(2) != 0 {
		t.Errorf("test did not clear the accumulator: %x", c.Phase(2))
	}
	c.ClockTo(5000)
	if c.Phase(2) != 0 || osc3(c, 5000) != 0 {
		t.Errorf("accumulator moved while test held: %x", c.Phase(2))
	}
	c.Write(reg(2, rCtrl), 0x20, 5000) // release
	c.ClockTo(5010)
	if want := uint32(10 * 0x1234); c.Phase(2) != want {
		t.Errorf("after release: %x, want %x", c.Phase(2), want)
	}
	// Pulse is held high while test is set.
	c.Write(reg(2, rCtrl), 0x48, 5010)
	c.Write(reg(2, rPwHi), 0x0f, 5010)
	if got := osc3(c, 5011); got != 0xff {
		t.Errorf("pulse under test: %02x", got)
	}
}

func TestTestBitNoiseRefill(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		p := params[m]
		c := New(m)
		setFreq(c, 0, 0x4000, 0)
		c.ClockTo(32 * 10)
		init := c.LFSR(0)
		if init == lfsrMask {
			t.Fatal("lfsr did not move")
		}
		c.Write(reg(0, rCtrl), 0x08, 320)
		// Nothing changes before the first bit is set.
		c.ClockTo(320 + uint64(p.fillBit1) - 1)
		if c.LFSR(0) != init {
			t.Errorf("%v: refilled early: %x", m, c.LFSR(0))
		}
		c.ClockTo(320 + uint64(p.fillBit1))
		if c.LFSR(0) != init|2 {
			t.Errorf("%v: bit 1 not set: %x", m, c.LFSR(0))
		}
		// The ones spread upward from the lowest set bit, one run of
		// zeros position per step.
		c.ClockTo(320 + uint64(p.fillStart) - 1)
		if c.LFSR(0) == lfsrMask {
			t.Errorf("%v: complete before the ripple started", m)
		}
		c.ClockTo(320 + uint64(p.fillDone()))
		if c.LFSR(0) != lfsrMask {
			t.Errorf("%v: not refilled: %x", m, c.LFSR(0))
		}
		// Releasing test shifts the register once, as if the clock bit
		// had risen; it does not shift again until the next edge.
		c.Write(reg(0, rCtrl), 0x00, 320+uint64(p.fillDone()))
		c.ClockTo(320 + uint64(p.fillDone()) + 5)
		if want := lfsrNext(lfsrMask); c.LFSR(0) != want {
			t.Errorf("%v: after release %x, want %x", m, c.LFSR(0), want)
		}
	}
}

func TestFillLFSR(t *testing.T) {
	p := params[Model6581]
	// A single set bit at 11: bits above it fill one step apart from
	// fillStart, bits below it fill upward from bit 2.
	s := uint32(1 << 11)
	at := func(d uint32) uint32 { return fillLFSR(s, d, &p) }
	if got := at(p.fillStart - 1); got != s|2 {
		t.Errorf("before start: %x", got)
	}
	if got := at(p.fillStart); got != s|2|1<<12|1<<2 {
		t.Errorf("at start: %x", got)
	}
	if got := at(p.fillStart + p.fillStep); got != s|2|1<<12|1<<13|1<<2|1<<3 {
		t.Errorf("one step later: %x", got)
	}
}

func TestHardSync(t *testing.T) {
	// Voice 1 synced by voice 3. Voice 3 MSB rises at 2^23 / $8000 = 256.
	c := clean(Model6581)
	setFreq(c, 2, 0x8000, 0)
	setFreq(c, 0, 0x0100, 0)
	c.Write(reg(0, rCtrl), 0x02, 0)
	c.ClockTo(255)
	if want := uint32(255 * 0x100); c.Phase(0) != want {
		t.Fatalf("before edge: %x, want %x", c.Phase(0), want)
	}
	// The reset comes one clock after the source MSB rose: that clock
	// adds the step to the cleared accumulator.
	c.ClockTo(256)
	if want := uint32(256 * 0x100); c.Phase(0) != want {
		t.Errorf("reset at the edge clock: %x, want %x", c.Phase(0), want)
	}
	c.ClockTo(257)
	if c.Phase(0) != 0x100 {
		t.Errorf("not reset after the edge: %x", c.Phase(0))
	}
	c.ClockTo(260)
	if want := uint32(4 * 0x100); c.Phase(0) != want {
		t.Errorf("after edge: %x, want %x", c.Phase(0), want)
	}
	// The falling edge (wrap at 512) does not sync.
	c.ClockTo(512 + 3)
	if want := uint32(260-256+252+3) * 0x100; c.Phase(0) != want&accMask {
		// the edge at 256 + 256 = 512 wraps msb 1 -> 0, no reset;
		// the next rising edge is at 768.
		t.Errorf("falling edge reset: %x, want %x", c.Phase(0), want)
	}
	// Voice 2 is synced by voice 1, voice 3 by voice 2.
	c = clean(Model6581)
	setFreq(c, 0, 0x8000, 0)
	setFreq(c, 1, 0x0100, 0)
	c.Write(reg(1, rCtrl), 0x02, 0)
	c.ClockTo(257)
	if want := uint32(0x100); c.Phase(1) != want {
		t.Errorf("voice 2 by voice 1: %x, want %x", c.Phase(1), want)
	}
	c = clean(Model6581)
	setFreq(c, 1, 0x8000, 0)
	setFreq(c, 2, 0x0100, 0)
	c.Write(reg(2, rCtrl), 0x02, 0)
	c.ClockTo(257)
	if want := uint32(0x100); c.Phase(2) != want {
		t.Errorf("voice 3 by voice 2: %x, want %x", c.Phase(2), want)
	}
}

func TestRingModulation(t *testing.T) {
	c := clean(Model6581)
	setFreq(c, 0, 0x1000, 0)
	c.Write(reg(0, rCtrl), 0x10, 0)
	c.ClockTo(0x100) // acc $100000, triangle $200
	if got := c.Wave(0); got != 0x200 {
		t.Fatalf("plain triangle %03x", got)
	}
	// Ring modulation inverts the triangle while the source msb is clear
	// (measured against the reference chip; the data sheet describes the
	// complement). Freeze voice 1 with freq 0 and run voice 3.
	c.Write(reg(0, rCtrl), 0x14, 0x100)
	setFreq(c, 0, 0, 0x100)
	c.ClockTo(0x102)
	if got := c.Wave(0); got != 0xdfe { // $200 inverted
		t.Errorf("ring with msb 0: %03x, want dfe", got)
	}
	setFreq(c, 2, 0x8000, 0x102)
	c.ClockTo(0x102 + 300) // voice 3 acc = 300*$8000 wraps to msb set
	if c.Phase(2)&accMSB == 0 {
		t.Fatalf("voice 3 msb clear: %x", c.Phase(2))
	}
	if got := c.Wave(0); got != 0x200 {
		t.Errorf("ring with msb 1: %03x, want 200", got)
	}
	// Without the ring bit the source msb is ignored.
	c.Write(reg(0, rCtrl), 0x10, 0x102+300)
	c.ClockTo(0x102 + 302)
	if got := c.Wave(0); got != 0x200 {
		t.Errorf("ring off: %03x", got)
	}
}

func TestSawtoothIgnoresRing(t *testing.T) {
	c := clean(Model6581)
	setFreq(c, 0, 0x1000, 0)
	c.Write(reg(0, rCtrl), 0x24, 0)
	c.ClockTo(0x100)
	if got := c.Wave(0); got != 0x100 {
		t.Errorf("saw: %03x", got)
	}
}

func TestCombinedHook(t *testing.T) {
	c := New(Model6581)
	var gotSel uint8
	c.SetCombiner(func(m Model, sel uint8, w Waves) uint16 {
		gotSel = sel
		return 0x123
	})
	setFreq(c, 2, 0x1000, 0)
	c.Write(reg(2, rCtrl), 0x30, 0)
	if got := osc3(c, 10); got != 0x12 || gotSel != SelTriangle|SelSawtooth {
		t.Errorf("hook: out=%02x sel=%d", got, gotSel)
	}
	c.SetCombiner(nil)
	c.Write(reg(2, rCtrl), 0x20, 10)
	gotSel = 0
	osc3(c, 11)
	if gotSel != 0 {
		t.Error("single waveform went through the combiner")
	}
}

func TestPotRegisters(t *testing.T) {
	c := New(Model6581)
	if c.Read(regPotX, 0) != 0xff || c.Read(regPotY, 0) != 0xff {
		t.Error("default pot is not $FF")
	}
	c.SetPot(0x12, 0x34)
	if c.Read(regPotX, 1) != 0x12 || c.Read(regPotY, 1) != 0x34 {
		t.Error("pot not settable")
	}
	// Mirrors are the machine's job, but the chip masks to 5 bits.
	if c.Read(0x20|regPotX, 2) != 0x12 {
		t.Error("register not masked")
	}
}

func TestBusDecay(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		c := New(m)
		d := uint64(c.par.busDecay)
		// Without a read the value lasts busDecay cycles.
		c.Write(0x00, 0x5a, 100)
		if got := c.Read(0x1d, 100+d-1); got != 0x5a {
			t.Errorf("%v: before decay %02x", m, got)
		}
		c = New(m)
		c.Write(0x00, 0x5a, 100)
		if got := c.Read(0x0e, 100+d); got != 0 {
			t.Errorf("%v: after decay %02x", m, got)
		}
		// Each read of a write-only register halves the time left.
		c = New(m)
		c.Write(0x00, 0x5a, 100)
		if got := c.Read(0x04, 100+d/2); got != 0x5a {
			t.Fatalf("%v: first read %02x", m, got)
		}
		left := d - d/2
		if got := c.Read(0x04, 100+d/2+left/2-1); got != 0x5a {
			t.Errorf("%v: second read %02x, want 5a", m, got)
		}
		c.Write(0x00, 0x5a, 100)
		c.Read(0x04, 100+d/2)
		if got := c.Read(0x04, 100+d/2+left/2); got != 0 {
			t.Errorf("%v: halved bus still alive: %02x", m, got)
		}
		// A new write refreshes it, a pot read replaces it.
		c = New(m)
		c.Write(0x01, 0xa5, 100+d)
		c.Read(regPotX, 100+d+5)
		if got := c.Read(0x02, 100+d+10); got != 0xff {
			t.Errorf("%v: pot value on the bus: %02x", m, got)
		}
	}
	if params[Model6581].busDecay >= params[Model8580].busDecay {
		t.Error("8580 bus should hold longer than 6581")
	}
}

func TestRateTable(t *testing.T) {
	att := [16]float64{2, 8, 16, 24, 38, 56, 68, 80, 100, 250, 500, 800, 1000, 3000, 5000, 8000}
	for i, ms := range att {
		est := int(ms*1000/256) + 1
		d := int(rateTable[i]) - est
		if d < 0 || d > 2 {
			t.Errorf("rate %d: table %d, estimate %d", i, rateTable[i], est)
		}
	}
}

func TestExpPeriodTotal(t *testing.T) {
	sum := 0
	for l := 255; l >= 1; l-- {
		sum += int(expPeriodFor(uint8(l)))
	}
	if sum != 756 {
		t.Errorf("ticks 255 to 0: %d, want 756", sum)
	}
}

// startEnv gates voice 3 on with the given AD and SR at cycle 0.
func startEnv(c *Chip, ad, sr byte) {
	c.Write(reg(2, rAD), ad, 0)
	c.Write(reg(2, rSR), sr, 0)
	c.Write(reg(2, rCtrl), 0x01, 0)
}

func env3(c *Chip, cycle uint64) byte { return c.Read(regEnv3, cycle) }

func TestEnvelopeAttack(t *testing.T) {
	for _, r := range []byte{0, 3, 6, 9} {
		c := clean(Model6581)
		startEnv(c, r<<4, 0xf0)
		p := uint64(rateTable[r])
		if got := env3(c, p-1); got != 0 {
			t.Errorf("rate %d: before first tick %d", r, got)
		}
		if got := env3(c, p); got != 1 {
			t.Errorf("rate %d: first tick %d", r, got)
		}
		if got := env3(c, 255*p-1); got != 254 {
			t.Errorf("rate %d: before peak %d", r, got)
		}
		if got := env3(c, 255*p); got != 255 {
			t.Errorf("rate %d: peak %d", r, got)
		}
		// Sustain $F holds the peak.
		if got := env3(c, 255*p+100000); got != 255 {
			t.Errorf("rate %d: sustain %d", r, got)
		}
		if c.v[2].env.state != stateDecay {
			t.Errorf("rate %d: state %d after peak", r, c.v[2].env.state)
		}
	}
}

func TestEnvelopeDecayTiming(t *testing.T) {
	for _, r := range []byte{0, 4, 8} {
		c := clean(Model8580)
		startEnv(c, 0x00|r, 0x80) // attack 0, decay r, sustain $88
		pa, pd := uint64(rateTable[0]), uint64(rateTable[r])
		t0 := 255 * pa
		// Above 93 the exponential period is 1: 119 steps to 136.
		if got := env3(c, t0+119*pd-1); got != 137 {
			t.Errorf("rate %d: one step early: %d", r, got)
		}
		if got := env3(c, t0+119*pd); got != 136 {
			t.Errorf("rate %d: at sustain: %d", r, got)
		}
		if got := env3(c, t0+119*pd+200000); got != 136 {
			t.Errorf("rate %d: held: %d", r, got)
		}
	}
}

func TestEnvelopeRelease(t *testing.T) {
	for _, r := range []byte{0, 5, 9} {
		c := clean(Model6581)
		startEnv(c, 0x00, 0xf0|r)
		pa, pr := uint64(rateTable[0]), uint64(rateTable[r])
		t0 := 255 * pa
		c.Write(reg(2, rCtrl), 0x00, t0)
		if got := env3(c, t0+pr); got != 254 {
			t.Errorf("rate %d: first step %d", r, got)
		}
		// 756 rate counter matches, the last 30 steps one cycle late.
		total := 756*pr + 1
		if got := env3(c, t0+total-1); got != 1 {
			t.Errorf("rate %d: before end %d", r, got)
		}
		if got := env3(c, t0+total); got != 0 {
			t.Errorf("rate %d: end %d", r, got)
		}
		if got := env3(c, t0+total+10*pr*30); got != 0 {
			t.Errorf("rate %d: not frozen at zero: %d", r, got)
		}
	}
}

func TestExponentialSteps(t *testing.T) {
	// Record the cycle each level is reached on the release of 255 with
	// rate 0 and check the gap of each step.
	c := clean(Model6581)
	startEnv(c, 0x00, 0xf0)
	p := uint64(rateTable[0])
	t0 := 255 * p
	c.Write(reg(2, rCtrl), 0x00, t0)
	reached := map[int]uint64{255: t0}
	cur := 255
	for cyc := t0 + 1; cur > 0; cyc++ {
		if l := int(env3(c, cyc)); l != cur {
			if l != cur-1 {
				t.Fatalf("level jumped %d to %d", cur, l)
			}
			reached[l] = cyc
			cur = l
		}
	}
	per := func(l int) uint64 {
		switch {
		case l >= 94:
			return 1
		case l >= 55:
			return 2
		case l >= 27:
			return 4
		case l >= 15:
			return 8
		case l >= 7:
			return 16
		}
		return 30
	}
	for l := 255; l >= 1; l-- {
		want := per(l) * p
		if l == 93 {
			// The first step with a period above 1 comes one cycle after
			// its rate counter match; the later steps keep that offset.
			want++
		}
		if got := reached[l-1] - reached[l]; got != want {
			t.Errorf("step %d to %d took %d cycles, want %d", l, l-1, got, want)
		}
	}
}

func TestSustainLevels(t *testing.T) {
	for s := byte(0); s < 16; s++ {
		c := clean(Model6581)
		startEnv(c, 0x00, s<<4)
		want := s * 17
		if got := env3(c, 20000); got != want {
			t.Errorf("sustain %d: level %d, want %d", s, got, want)
		}
		if got := env3(c, 120000); got != want {
			t.Errorf("sustain %d: not held, level %d", s, got)
		}
	}
}

func TestSustainChangedDuringHold(t *testing.T) {
	c := clean(Model6581)
	startEnv(c, 0x00, 0x80)
	if got := env3(c, 20000); got != 0x88 {
		t.Fatalf("level %d", got)
	}
	c.Write(reg(2, rSR), 0x20, 20000) // lower sustain: decay continues
	if got := env3(c, 60000); got != 0x22 {
		t.Errorf("lowered sustain: %d", got)
	}
	c.Write(reg(2, rSR), 0xc0, 60000) // raise: the level never climbs back
	if got := env3(c, 100000); got > 0x22 {
		t.Errorf("raised sustain: %d", got)
	}
}

func TestGateRetrigger(t *testing.T) {
	c := clean(Model6581)
	startEnv(c, 0x00, 0xf0)
	c.Write(reg(2, rCtrl), 0x00, 5000)
	l := env3(c, 6000)
	if l == 255 || l == 0 {
		t.Fatalf("release level %d", l)
	}
	c.Write(reg(2, rCtrl), 0x01, 6000) // attack continues from the level
	if got := env3(c, 6000+9*uint64(255-l)+20); got != 255 {
		t.Errorf("retrigger did not reach peak: %d", got)
	}
}

func TestADSRDelayBug(t *testing.T) {
	c := clean(Model6581)
	startEnv(c, 0x90, 0xf0) // attack rate 9: period 977
	c.ClockTo(900)
	// Lower the period below the count of 900. The counter has to run
	// through the 15-bit wrap before it can match 9 again.
	c.Write(reg(2, rAD), 0x00, 900)
	wrap := uint64(0x8000 - 900 + 9)
	if got := env3(c, 900+wrap-1); got != 0 {
		t.Errorf("env moved before the wrap: %d", got)
	}
	if got := env3(c, 900+wrap); got != 1 {
		t.Errorf("env after wrap: %d, want 1", got)
	}
	if got := env3(c, 900+wrap+9); got != 2 {
		t.Errorf("env after next tick: %d, want 2", got)
	}
	// With the period raised instead, no wrap is needed.
	c = clean(Model6581)
	startEnv(c, 0x00, 0xf0)
	c.ClockTo(4)
	c.Write(reg(2, rAD), 0x90, 4)
	if got := env3(c, 977); got != 1 {
		t.Errorf("raised period: %d, want 1", got)
	}
}

func TestMixer(t *testing.T) {
	c := New(Model6581)
	c.SetMixer(nil)
	c.Write(regModeVol, 0x0f, 0)
	f := &Frame{Volume: 15, Env: [3]uint8{255, 255, 255}}
	f.Wave = [3]uint16{0xfff, 0x800, 0}
	m := LinearMixer{}
	if got, want := m.Mix(f), int32(((0x7ff*255)+(0-0x800*255))*15)>>10; got != want {
		t.Errorf("mix %d, want %d", got, want)
	}
	f.Mode = ModeVoice3Off
	if got, want := m.Mix(f), int32(0x7ff*255*15)>>10; got != want {
		t.Errorf("3 off: %d, want %d", got, want)
	}
	f.Route = RouteVoice3
	if got, want := m.Mix(f), int32(((0x7ff*255)+(0-0x800*255))*15)>>10; got != want {
		t.Errorf("3 off with filter route: %d, want %d", got, want)
	}
	f.Volume = 0
	if m.Mix(f) != 0 {
		t.Error("volume 0 not silent")
	}
}

func TestOutputMatchesFrames(t *testing.T) {
	c := New(Model6581)
	c.SetMixer(LinearMixer{})
	c.Write(regModeVol, 0x0f, 0)
	startEnv(c, 0x00, 0xf0)
	setFreq(c, 2, 0x2000, 0)
	c.Write(reg(2, rCtrl), 0x21, 0)
	buf := make([]int32, 2000)
	c.Output(buf)
	if c.Cycle() != 2000 {
		t.Fatalf("cycle %d", c.Cycle())
	}
	ref := New(Model6581)
	ref.Write(regModeVol, 0x0f, 0)
	startEnv(ref, 0x00, 0xf0)
	setFreq(ref, 2, 0x2000, 0)
	ref.Write(reg(2, rCtrl), 0x21, 0)
	var any bool
	for i := range buf {
		ref.ClockTo(uint64(i + 1))
		f := ref.Frame()
		if want := (LinearMixer{}).Mix(f); buf[i] != want {
			t.Fatalf("sample %d: %d, want %d", i, buf[i], want)
		}
		if buf[i] != 0 {
			any = true
		}
	}
	if !any {
		t.Error("silent output")
	}
}

// --- property tests: jump equals step ---

// refStep clocks the chip one cycle at a time to the cycle.
func refStep(c *Chip, to uint64) {
	for c.now < to {
		c.step()
		c.now++
	}
}

func sameState(a, b *Chip) bool {
	return a.now == b.now && a.v == b.v && a.regs == b.regs &&
		a.bus == b.bus && a.busEnd == b.busEnd
}

// randomWrite applies one random register write to both chips.
func randomWrite(rng *rand.Rand, cs []*Chip, cycle uint64) {
	v := rng.Intn(3)
	var r int
	var val byte
	switch rng.Intn(10) {
	case 0, 1, 2:
		r = rFreqHi
		val = byte(rng.Intn(256))
		if rng.Intn(2) == 0 {
			val &= 0x0f
		}
	case 3:
		r = rFreqLo
		val = byte(rng.Intn(256))
	case 4:
		r = rPwHi
		val = byte(rng.Intn(16))
	case 5, 6, 7:
		r = rCtrl
		val = byte(rng.Intn(256))
		if rng.Intn(3) != 0 {
			val &^= 0xf0 &^ (0x10 << uint(rng.Intn(4))) // mostly one waveform
		}
		if rng.Intn(3) != 0 {
			val &^= ctrlTest
		}
	case 8:
		r = rAD
		val = byte(rng.Intn(256))
		if rng.Intn(2) == 0 {
			val &= 0x33
		}
	default:
		r = rSR
		val = byte(rng.Intn(256))
	}
	for _, c := range cs {
		c.Write(reg(v, r), val, cycle)
	}
}

func TestJumpEqualsStep(t *testing.T) {
	for _, m := range []Model{Model6581, Model8580} {
		for seed := int64(1); seed <= 60; seed++ {
			rng := rand.New(rand.NewSource(seed*7 + int64(m)))
			jump, step := New(m), New(m)
			var cycle uint64
			for op := 0; op < 40; op++ {
				switch g := rng.Intn(20); {
				case g < 12:
					cycle += uint64(rng.Intn(40))
				case g < 19:
					cycle += uint64(rng.Intn(3000))
				default:
					cycle += uint64(rng.Intn(60000))
				}
				// The step chip is advanced cycle by cycle before the
				// write, the jump chip by one catch-up inside Write.
				refStep(step, cycle)
				if rng.Intn(4) == 0 {
					a, b := osc3(jump, cycle), step.Read(regOsc3, cycle)
					if a != b {
						t.Fatalf("%v seed %d op %d: OSC3 %02x vs %02x", m, seed, op, a, b)
					}
					a, b = env3(jump, cycle), step.Read(regEnv3, cycle)
					if a != b {
						t.Fatalf("%v seed %d op %d: ENV3 %02x vs %02x", m, seed, op, a, b)
					}
				}
				randomWrite(rng, []*Chip{jump, step}, cycle)
				jump.ClockTo(cycle)
				if !sameState(jump, step) {
					t.Fatalf("%v seed %d op %d cycle %d: state differs\njump %+v\nstep %+v",
						m, seed, op, cycle, jump.v, step.v)
				}
			}
		}
	}
}

// TestJumpEqualsStepLongGaps skips the intermediate writes in a long run.
func TestJumpEqualsStepLongGaps(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	for n := 0; n < 20; n++ {
		jump, step := New(Model6581), New(Model6581)
		for _, r := range []int{0, 1, 2} {
			setFreq(jump, r, uint16(rng.Intn(0x10000)), 0)
			setFreq(step, r, uint16(rng.Intn(0x10000)), 0)
		}
		for v := 0; v < 3; v++ {
			f := uint16(rng.Intn(0x2000))
			setFreq(jump, v, f, 0)
			setFreq(step, v, f, 0)
			ctrl := byte(rng.Intn(4)<<4+1) | byte(rng.Intn(2))<<1
			ad := byte(rng.Intn(256)) & 0x77
			jump.Write(reg(v, rAD), ad, 0)
			step.Write(reg(v, rAD), ad, 0)
			jump.Write(reg(v, rCtrl), ctrl, 0)
			step.Write(reg(v, rCtrl), ctrl, 0)
		}
		jump.ClockTo(300000)
		refStep(step, 300000)
		if !sameState(jump, step) {
			t.Fatalf("run %d: state differs\njump %+v\nstep %+v", n, jump.v, step.v)
		}
	}
}

func TestNextEvent(t *testing.T) {
	for seed := int64(1); seed <= 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		c := New(Model6581)
		var cycle uint64
		for op := 0; op < 12; op++ {
			cycle += uint64(rng.Intn(500))
			c.ClockTo(cycle)
			randomWrite(rng, []*Chip{c}, cycle)
		}
		c.ClockTo(cycle)
		ev := c.NextEvent(cycle)
		ref := New(Model6581)
		ref.now, ref.v, ref.regs = c.now, c.v, c.regs
		type snap struct {
			lfsr  [3]uint32
			level [3]uint8
		}
		take := func(x *Chip) (s snap) {
			for i := range x.v {
				s.lfsr[i], s.level[i] = x.v[i].lfsr, x.v[i].env.level
			}
			return
		}
		base := take(ref)
		limit := cycle + 100000
		for ref.now < limit && ref.now < ev {
			refStep(ref, ref.now+1)
			if ref.now < ev && take(ref) != base {
				t.Fatalf("seed %d: state changed at %d before event %d", seed, ref.now, ev)
			}
		}
	}
}
