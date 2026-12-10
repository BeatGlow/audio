package mos6526

import (
	"math/rand"
	"reflect"
	"testing"
)

const palClock = 985248

var models = []struct {
	name  string
	model Model
	d     uint64 // extra cycles before IRQ asserts after the flag is set
}{
	{"6526A", MOS6526A, 0},
	{"6526", MOS6526, 1},
}

// setLatch writes a timer latch (A at reg 4, B at reg 6) in two cycles
// ending at cycle w.
func setLatch(c *Chip, reg byte, l uint16, w uint64) {
	c.Write(reg, byte(l), w-1)
	c.Write(reg+1, byte(l>>8), w)
}

// firstIRQ steps cycle by cycle from cycle from and returns the first cycle
// at which IRQ is asserted, or 0.
func firstIRQ(c *Chip, from, limit uint64) uint64 {
	for t := from; t <= limit; t++ {
		c.Advance(t)
		if c.IRQ() {
			return t
		}
	}
	return 0
}

// Per the model in doc.go: first decrement in W+3, underflow in W+L+2 with
// the counter showing the latch for two cycles and the flag set, period L+1.
// Sources: Lorenz's CIA1TB123 table (start: keep keep count count), his ICR01
// table (flag readable in the underflow cycle) and black-box reads through
// libsidplayfp 3.1.2, which show ...02 01 L L L-1 around an underflow.
func TestTimerAContinuous(t *testing.T) {
	const (
		L = 10
		W = 100
	)
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			c := New(m.model, palClock)
			setLatch(c, regTALo, L, 50)
			c.Write(regICR, 0x81, 60)
			c.Write(regCRA, crStart, W)
			// Start delay: no decrement in W+1 and W+2, first one in W+3.
			if got := c.Read(regTALo, W+2); got != L {
				t.Errorf("counter at W+2 = %d, want %d", got, L)
			}
			if got := c.Read(regTALo, W+3); got != L-1 {
				t.Errorf("counter at W+3 = %d, want %d", got, L-1)
			}
			u := uint64(W + L + 2)
			c2 := New(m.model, palClock)
			setLatch(c2, regTALo, L, 50)
			c2.Write(regCRA, crStart, W)
			if got := c2.Read(regTALo, u-1); got != 1 {
				t.Errorf("counter before underflow = %d, want 1", got)
			}
			for i, want := range []uint64{L, L, L - 1} {
				if got := c2.Read(regTALo, u+uint64(i)); uint64(got) != want {
					t.Errorf("counter at underflow+%d = %d, want %d", i, got, want)
				}
			}
			// Several periods, each detected through the IRQ line.
			for i := range 4 {
				want := u + uint64(i)*(L+1) + m.d
				got := firstIRQ(c, c.cur+1, want+L+5)
				if got != want {
					t.Fatalf("underflow %d: IRQ at %d, want %d", i, got, want)
				}
				if v := c.Read(regICR, got); v != 0x81 {
					t.Fatalf("ICR = %#x, want 0x81", v)
				}
			}
		})
	}
}

func TestTimerAOneShot(t *testing.T) {
	c := New(MOS6526A, palClock)
	setLatch(c, regTALo, 5, 10)
	c.Write(regCRA, crStart|crOneShot, 20)
	u := uint64(20 + 5 + 2)
	if v := c.Read(regCRA, u-1); v&crStart == 0 {
		t.Errorf("start bit cleared before underflow: %#x", v)
	}
	if v := c.Read(regCRA, u); v&crStart != 0 {
		t.Errorf("start bit still set at underflow: %#x", v)
	}
	if got := c.Read(regTALo, u+50); got != 5 {
		t.Errorf("counter after one-shot = %d, want latch 5", got)
	}
	if v := c.Read(regICR, u+50); v != IntTimerA {
		t.Errorf("ICR = %#x, want exactly one flag", v)
	}
	c.Advance(u + 500)
	if v := c.Read(regICR, u+501); v != 0 {
		t.Errorf("ICR after one-shot = %#x, want 0", v)
	}
}

// Lorenz's ICR01 table: a read in U-1 sees no flag, a read in the
// underflow cycle U sees it and clears it, and on the 6526 that read
// also stops the interrupt, which would assert in U+1.
func TestICRReadInUnderflowCycle(t *testing.T) {
	const U = 20 + 5 + 2
	c := New(MOS6526, palClock)
	setLatch(c, regTALo, 5, 10)
	c.Write(regICR, 0x81, 15)
	c.Write(regCRA, crStart|crOneShot, 20)
	if v := c.Read(regICR, U-1); v != 0 {
		t.Fatalf("ICR before underflow = %#x, want 0", v)
	}
	if v := c.Read(regICR, U) & IntTimerA; v == 0 {
		t.Fatal("ICR in underflow cycle has no timer A flag")
	}
	if got := firstIRQ(c, U+1, U+20); got != 0 {
		t.Errorf("IRQ at %d after the flag was read in the underflow cycle", got)
	}
}

func TestForceLoad(t *testing.T) {
	c := New(MOS6526A, palClock)
	setLatch(c, regTALo, 0x1234, 10)
	c.Write(regTALo, 0x99, 11) // latch changes, counter does not
	if got := c.Read(regTALo, 12); got != 0x34 {
		t.Fatalf("counter low = %#x, want 0x34", got)
	}
	c.Write(regCRA, crLoad, 13)
	if got := c.Read(regTALo, 14); got != 0x99 {
		t.Errorf("counter low after force load = %#x, want 0x99", got)
	}
	if got := c.Read(regTAHi, 14); got != 0x12 {
		t.Errorf("counter high after force load = %#x, want 0x12", got)
	}
	if v := c.Read(regCRA, 15); v&crLoad != 0 {
		t.Errorf("force load bit reads back set: %#x", v)
	}
	if got := c.Read(regTALo, 100); got != 0x99 {
		t.Errorf("stopped counter moved to %#x", got)
	}
}

// B counts underflows of A: A latch 4 gives underflows every 5 cycles; B
// latch 2 underflows on its third count.
func TestTimerBCountsA(t *testing.T) {
	const WA = 100
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			c := New(m.model, palClock)
			setLatch(c, regTALo, 4, 20)
			setLatch(c, regTBLo, 2, 30)
			c.Write(regICR, 0x82, 40)
			c.Write(regCRB, crStart|0x40, 50)
			c.Write(regCRA, crStart, WA)
			ua := func(i uint64) uint64 { return WA + 4 + 2 + i*5 } // A underflows
			if got := c.Read(regTBLo, ua(0)-1); got != 2 {
				t.Errorf("B before first A underflow = %d, want 2", got)
			}
			if got := c.Read(regTBLo, ua(1)); got != 0 {
				t.Errorf("B after two counts = %d, want 0", got)
			}
			want := ua(2) + m.d
			if got := firstIRQ(c, c.cur+1, want+10); got != want {
				t.Fatalf("B underflow IRQ at %d, want %d", got, want)
			}
			if got := c.Read(regTBLo, want); got != 2 {
				t.Errorf("B reload = %d, want 2", got)
			}
			if v := c.Read(regICR, want); v != 0x80|IntTimerA|IntTimerB {
				t.Errorf("ICR = %#x, want A and B flags with bit 7", v)
			}
		})
	}
}

func TestICRReadReleasesIRQ(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			c := New(m.model, palClock)
			setLatch(c, regTALo, 3, 10)
			c.Write(regICR, 0x81, 11)
			c.Write(regCRA, crStart, 12)
			at := firstIRQ(c, 13, 100)
			if at != 12+3+2+m.d {
				t.Fatalf("IRQ at %d", at)
			}
			if v := c.Read(regICR, at); v != 0x81 {
				t.Fatalf("ICR = %#x, want 0x81", v)
			}
			if c.IRQ() {
				t.Error("IRQ still asserted after ICR read")
			}
			if v := c.Read(regICR, at+1); v != 0 {
				t.Errorf("flags not cleared: %#x", v)
			}
		})
	}
}

// IRQ asserts one cycle later on the 6526 than on the 6526A, and NextEvent
// brackets it.
func TestModelIRQDifference(t *testing.T) {
	const U = 100 + 6 + 2
	got := map[Model]uint64{}
	for _, m := range models {
		c := New(m.model, palClock)
		setLatch(c, regTALo, 6, 90)
		c.Write(regICR, 0x81, 95)
		c.Write(regCRA, crStart, 100)
		nx := c.NextEvent(101)
		if nx != U {
			t.Errorf("%s: NextEvent = %d, want flag cycle %d", m.name, nx, U)
		}
		got[m.model] = firstIRQ(c, 102, 200)
		if got[m.model] < nx {
			t.Errorf("%s: IRQ at %d before NextEvent %d", m.name, got[m.model], nx)
		}
		if m.model == MOS6526 {
			// After the flag is set the assertion is scheduled exactly.
			c2 := New(m.model, palClock)
			setLatch(c2, regTALo, 6, 90)
			c2.Write(regICR, 0x81, 95)
			c2.Write(regCRA, crStart, 100)
			if nx := c2.NextEvent(U); nx != U+1 {
				t.Errorf("6526: NextEvent after flag = %d, want %d", nx, U+1)
			}
		}
	}
	if got[MOS6526] != got[MOS6526A]+1 {
		t.Errorf("IRQ cycles 6526=%d 6526A=%d, want one apart", got[MOS6526], got[MOS6526A])
	}
}

func TestUnmaskPendingFlag(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			c := New(m.model, palClock)
			setLatch(c, regTALo, 3, 10)
			c.Write(regCRA, crStart|crOneShot, 12)
			c.Advance(50)
			if c.IRQ() {
				t.Fatal("IRQ asserted with the flag masked")
			}
			c.Write(regICR, 0x81, 60)
			if c.IRQ() {
				t.Error("IRQ in the write cycle itself")
			}
			if nx := c.NextEvent(60); nx != 61+m.d {
				t.Errorf("NextEvent = %d, want %d", nx, 61+m.d)
			}
			if got := firstIRQ(c, 61, 70); got != 61+m.d {
				t.Errorf("IRQ at %d, want %d", got, 61+m.d)
			}
			c.Write(regICR, 0x01, 80) // masking again releases it
			if c.IRQ() {
				t.Error("IRQ still asserted after mask cleared")
			}
		})
	}
}

func TestPortsDefaultHigh(t *testing.T) {
	c := New(MOS6526, palClock)
	if got := c.Read(regPRA, 1); got != 0xff {
		t.Errorf("PRA = %#x, want 0xff", got)
	}
	c.Write(regDDRA, 0x0f, 2)
	c.Write(regPRA, 0x05, 3)
	c.PortA = func() byte { return 0xa0 }
	if got := c.Read(regPRA, 4); got != 0xa5 {
		t.Errorf("PRA = %#x, want 0xa5", got)
	}
	if got := c.OutA(); got != 0xf5 {
		t.Errorf("OutA = %#x, want 0xf5", got)
	}
}

func TestPB6Output(t *testing.T) {
	const W, L = 20, 4
	u := uint64(W + L + 2)
	t.Run("toggle", func(t *testing.T) {
		c := New(MOS6526A, palClock)
		setLatch(c, regTALo, L, 10)
		c.Write(regCRA, crStart|crPBOn|crToggle, W)
		if got := c.Read(regPRB, u-1); got&0x40 == 0 {
			t.Error("PB6 low before first underflow, want high after start")
		}
		if got := c.Read(regPRB, u); got&0x40 != 0 {
			t.Error("PB6 high at first underflow, want toggled low")
		}
		if got := c.Read(regPRB, u+L+1); got&0x40 == 0 {
			t.Error("PB6 low after second underflow, want high")
		}
	})
	t.Run("pulse", func(t *testing.T) {
		c := New(MOS6526A, palClock)
		setLatch(c, regTALo, L, 10)
		c.Write(regCRA, crStart|crPBOn, W)
		for _, tc := range []struct {
			cycle uint64
			high  bool
		}{{u - 1, false}, {u, true}, {u + 1, false}} {
			if got := c.Read(regPRB, tc.cycle)&0x40 != 0; got != tc.high {
				t.Errorf("PB6 at %d = %v, want %v", tc.cycle, got, tc.high)
			}
		}
	})
}

func TestSerialRegister(t *testing.T) {
	c := New(MOS6526A, palClock)
	setLatch(c, regTALo, 1, 10)
	c.Write(regCRA, crStart|0x40, 20)
	c.Write(regSDR, 0xa5, 21)
	// Underflows at 20+1+2+2i; the 16th (i=15) completes the byte.
	last := uint64(20 + 1 + 2 + 2*15)
	if v := c.Read(regICR, last-1); v&IntSP != 0 {
		t.Fatalf("SP set before 16th underflow: %#x", v)
	}
	if v := c.Read(regICR, last); v&IntSP == 0 {
		t.Fatalf("SP not set after 8 shifts: %#x", v)
	}
	if got := c.Read(regSDR, last+2); got != 0xa5 {
		t.Errorf("SDR = %#x", got)
	}
}

// todChip returns a chip where one power line tick takes 10 cycles, so a
// tenth takes 60 cycles at 60 Hz and 50 at 50 Hz.
func todChip(m Model) *Chip { return New(m, 600) }

func setTOD(c *Chip, hh, mm, ss, t byte, w uint64) uint64 {
	c.Write(regTODHour, hh, w)
	c.Write(regTODMin, mm, w+1)
	c.Write(regTODSec, ss, w+2)
	c.Write(regTOD10ths, t, w+3)
	return w + 3
}

func TestTODCountAndRollover(t *testing.T) {
	c := todChip(MOS6526A)
	setTOD(c, 0x11, 0x59, 0x59, 9, 1) // start at cycle 4
	// First tenth after 6 ticks, tick 6 in cycle 60.
	if got := c.Read(regTOD10ths, 59); got != 9 {
		t.Fatalf("tenths at 59 = %d, want 9", got)
	}
	c.Advance(60)
	// 11:59:59.9 AM -> 12:00:00.0 PM.
	h, m, sec, ten := c.Read(regTODHour, 60), c.Read(regTODMin, 60), c.Read(regTODSec, 60), c.Read(regTOD10ths, 60)
	if h != 0x92 || m != 0 || sec != 0 || ten != 0 {
		t.Errorf("rollover = %#x:%#x:%#x.%d, want 0x92:0:0.0", h, m, sec, ten)
	}
	// 12 PM -> 1 PM after an hour is too long to run; check the step directly.
	c.tod = [4]byte{9, 0x59, 0x59, 0x12}
	c.todIncrement()
	if c.tod != [4]byte{0, 0, 0, 0x01} {
		t.Errorf("12 -> 1 = %#x", c.tod)
	}
	c.tod = [4]byte{9, 0x59, 0x59, 0x89}
	c.todIncrement()
	if c.tod[todHour] != 0x90 {
		t.Errorf("9 PM -> %#x, want 0x90", c.tod[todHour])
	}
}

func TestTOD50Hz(t *testing.T) {
	c := todChip(MOS6526A)
	c.SetTOD(50)
	c.Write(regCRA, 0x80, 1)
	setTOD(c, 0x01, 0, 0, 0, 2) // start at cycle 5; ticks every 12 cycles
	// Ticks at 12, 24, ...; the 5th at 60 completes the first tenth.
	if got := c.Read(regTOD10ths, 59); got != 0 {
		t.Fatalf("tenths early = %d", got)
	}
	if got := c.Read(regTOD10ths, 60); got != 1 {
		t.Errorf("tenths after 5 ticks = %d, want 1", got)
	}
}

func TestTODLatchAndStop(t *testing.T) {
	c := todChip(MOS6526A)
	setTOD(c, 0x01, 0, 0, 0, 1) // ticks at 10n, tenths from cycle 60
	if got := c.Read(regTODHour, 70); got != 0x01 {
		t.Fatalf("hours = %#x", got)
	}
	// 11 tenths by cycle 700, but the reads below see the latch from 70.
	if got := c.Read(regTODSec, 700); got != 0 {
		t.Errorf("latched seconds = %d, want 0", got)
	}
	if got := c.Read(regTOD10ths, 700); got != 1 {
		t.Errorf("latched tenths = %d, want 1", got)
	}
	// The tenths read released the latch.
	if got := c.Read(regTODSec, 700); got != 1 {
		t.Errorf("live seconds = %d, want 1", got)
	}
	if got := c.Read(regTOD10ths, 700); got != 1 {
		t.Errorf("live tenths = %d, want 1", got)
	}
	// Writing hours stops the clock until tenths are written.
	c.Write(regTODHour, 0x02, 710)
	c.Advance(2000)
	if got := c.Read(regTOD10ths, 2000); got != 1 {
		t.Errorf("tenths moved to %d while stopped", got)
	}
	c.Write(regTOD10ths, 0, 2001)
	// Ticks stay on the global grid (cycle 10n): the restart sees tick 200
	// done, so the sixth tick after it is tick 206 in cycle 2060.
	if got := c.Read(regTOD10ths, 2059); got != 0 {
		t.Errorf("tenths = %d before the sixth tick", got)
	}
	if got := c.Read(regTOD10ths, 2060); got != 1 {
		t.Errorf("tenths = %d after restart, want 1", got)
	}
}

func TestTODAlarm(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			c := todChip(m.model)
			c.Write(regCRB, 0x80, 1)
			c.Write(regTODHour, 0x01, 2)
			c.Write(regTODMin, 0, 3)
			c.Write(regTODSec, 0x01, 4)
			c.Write(regTOD10ths, 0, 5)
			c.Write(regCRB, 0, 6)
			c.Write(regICR, 0x84, 7)
			setTOD(c, 0x01, 0, 0, 0, 8) // running from cycle 11
			if nx := c.NextEvent(12); nx > 610+m.d {
				t.Errorf("NextEvent = %d, past the alarm", nx)
			}
			// The restart in cycle 11 follows tick 1, so tenths come at
			// ticks 7, 13, ...; the tenth after 1.0 s is tick 61, cycle 610.
			if got := firstIRQ(c, 12, 700); got != 610+m.d {
				t.Errorf("alarm IRQ at %d, want %d", got, 610+m.d)
			}
			if v := c.Read(regICR, 700); v != 0x84 {
				t.Errorf("ICR = %#x, want 0x84", v)
			}
		})
	}
}

// randomOps drives a chip with random but plausible traffic: small latches
// so that underflows are frequent.
func randomOps(r *rand.Rand, n int, fn func(reg, v byte, write bool, cycle uint64)) {
	var cycle uint64 = 1
	regs := []byte{regTALo, regTAHi, regTBLo, regTBHi, regICR, regICR, regCRA, regCRB,
		regCRA, regCRB, regSDR, regTODHour, regTODMin, regTODSec, regTOD10ths, regPRB}
	for range n {
		cycle += uint64(r.Intn(40))
		reg := regs[r.Intn(len(regs))]
		v := byte(r.Intn(256))
		switch reg {
		case regTAHi, regTBHi:
			v &= 1
		case regICR:
			v = byte(r.Intn(256))&0x9f | 0x80*byte(r.Intn(2))
			if r.Intn(2) == 0 {
				v &= 0x7f
			}
		case regCRA, regCRB:
			v &= 0xff
			if r.Intn(3) > 0 {
				v |= crStart
			}
		}
		fn(reg, v, r.Intn(3) != 0 || reg == regICR && r.Intn(2) == 0, cycle)
	}
}

// Advancing in one jump must equal advancing a cycle at a time.
func TestBulkMatchesStepwise(t *testing.T) {
	for seed := int64(1); seed <= 60; seed++ {
		for _, m := range models {
			bulk, step := New(m.model, 100), New(m.model, 100)
			r := rand.New(rand.NewSource(seed))
			randomOps(r, 60, func(reg, v byte, write bool, cycle uint64) {
				for t := step.cur + 1; t < cycle; t++ {
					step.Advance(t)
				}
				if write {
					bulk.Write(reg, v, cycle)
					step.Write(reg, v, cycle)
				} else if g, w := bulk.Read(reg, cycle), step.Read(reg, cycle); g != w {
					t.Fatalf("seed %d %s: read %d at %d: bulk %#x, step %#x", seed, m.name, reg, cycle, g, w)
				}
				// todNext caches the next TOD tick and may be unknown on
				// one side only.
				b, s := *bulk, *step
				b.todNext, s.todNext = 0, 0
				if !reflect.DeepEqual(b, s) {
					t.Fatalf("seed %d %s: state differs at %d:\nbulk %+v\nstep %+v", seed, m.name, cycle, *bulk, *step)
				}
			})
		}
	}
}

// IRQ must not change before the cycle NextEvent returns.
func TestNextEventNeverLate(t *testing.T) {
	changes := 0
	for seed := int64(1); seed <= 150; seed++ {
		for _, m := range models {
			c := New(m.model, 100)
			r := rand.New(rand.NewSource(seed))
			randomOps(r, 60, func(reg, v byte, write bool, cycle uint64) {
				if write {
					c.Write(reg, v, cycle)
				} else {
					c.Read(reg, cycle)
				}
				nx := c.NextEvent(cycle)
				probe := *c
				before := probe.IRQ()
				for u := cycle + 1; u <= cycle+400; u++ {
					probe.Advance(u)
					if probe.IRQ() != before {
						changes++
						if nx > u {
							t.Fatalf("seed %d %s: IRQ changed at %d, NextEvent %d", seed, m.name, u, nx)
						}
						break
					}
					if u >= nx {
						break // allowed: the event may not change the output
					}
				}
			})
		}
	}
	if changes == 0 {
		t.Fatal("no IRQ change was exercised")
	}
}

// Lorenz's CIA1TB123 table: the counter in the four cycles after a CRB
// write, for the old and new control values. keep: unchanged, count:
// decremented, load: the latch. Our choice where it differs: a force load
// takes effect at once, so the first cycle after a load write is not
// checked (no 6510 read of the counter can come that early).
func TestTimerControlPipeline(t *testing.T) {
	const (
		W     = 100
		latch = 0x50
		start = 0xf0
	)
	for _, tc := range []struct {
		old, new byte
		seq      string // one letter per cycle W+1..W+4: k keep, c count, l load
	}{
		{0x00, 0x01, "kkcc"},
		{0x01, 0x00, "cckk"},
		{0x00, 0x10, "-lkk"},
		{0x00, 0x11, "-lkc"},
		{0x01, 0x10, "-lkk"},
		{0x01, 0x01, "cccc"},
	} {
		c := New(MOS6526, palClock)
		setLatch(c, regTBLo, start, 10) // stopped: the counter takes it
		c.Write(regCRB, tc.old, 20)
		c.Write(regTBLo, latch, 60) // the low latch only; the counter stays
		prev := c.Read(regTBLo, W)
		c.Write(regCRB, tc.new, W)
		for i, k := range tc.seq {
			got := c.Read(regTBLo, W+1+uint64(i))
			want := prev
			switch k {
			case 'c':
				want = prev - 1
			case 'l':
				want = latch
			case '-':
				prev = got
				continue
			}
			if got != want {
				t.Errorf("%02x->%02x: counter at W+%d = %#x, want %#x (%s)", tc.old, tc.new, i+1, got, want, tc.seq)
			}
			prev = got
		}
	}
}

// A one-shot underflow in the two cycles a stopped timer still counts ends
// the timer; a later start must count and underflow again. Seen in
// Pojedynek z Blizniakami, which stops its NMI timer as a one-shot.
func TestRestartAfterOneShotInStopWindow(t *testing.T) {
	c := New(MOS6526, palClock)
	setLatch(c, regTBLo, 4, 10)
	c.Write(regICR, 0x82, 11)
	c.Write(regCRB, crStart|crLoad, 20) // counts from 24, underflow in 27
	c.Write(regCRB, crOneShot, 26)      // stop; 27 and 28 still count
	if v := c.Read(regICR, 40); v&IntTimerB == 0 {
		t.Fatalf("ICR = %#x, want the underflow in the stop window", v)
	}
	c.Write(regCRB, crStart|crLoad, 100)
	// Counts from 104, underflow in 107, IRQ one cycle later on the 6526.
	if got := firstIRQ(c, 101, 200); got != 108 {
		t.Errorf("IRQ after restart at %d, want 108", got)
	}
}
