package mos6526

import "math"

// Model selects the chip revision.
type Model int

const (
	// MOS6526 is the original chip. Its IRQ output asserts one cycle later
	// than the 6526A after an ICR flag is set.
	MOS6526 Model = iota
	// MOS6526A is the revised chip.
	MOS6526A
)

// ICR bits.
const (
	IntTimerA byte = 1 << iota
	IntTimerB
	IntAlarm
	IntSP
	IntFlag
)

// Register numbers.
const (
	regPRA = iota
	regPRB
	regDDRA
	regDDRB
	regTALo
	regTAHi
	regTBLo
	regTBHi
	regTOD10ths
	regTODSec
	regTODMin
	regTODHour
	regSDR
	regICR
	regCRA
	regCRB
)

const never = math.MaxUint64

// Chip is one CIA. The zero value is not usable; call [New].
type Chip struct {
	// PortA and PortB return the levels on the port pins. Nil means all
	// ones, as with no keyboard or joystick attached.
	PortA, PortB func() byte

	model Model
	clock uint64 // CPU clock in Hz
	hz    uint64 // power line frequency driving TOD
	cur   uint64 // chip is run through this cycle
	now   uint64 // target of the advance in progress

	a, b                 timer
	pra, prb, ddra, ddrb byte

	flags, mask byte
	irq         bool
	irqAt       uint64 // cycle IRQ asserts, never if none scheduled
	pend        struct {
		at   uint64
		bits byte
	} // flags that become visible at a future cycle

	sdr       byte
	sdrActive bool
	sdrN      int

	tod, alarm, latch [4]byte
	latched           bool
	todStopped        bool
	todBase, todN     uint64 // power line ticks counted since todBase
	todNext           uint64 // cycle of tick todN+1, 0 if not known
	pre               uint64 // ticks since the last tenth
}

// New returns a reset chip. clock is the CPU clock in Hz (985248 for PAL,
// 1022727 for NTSC); it sets the length of a TOD power line tick. The power
// line starts at 60 Hz.
func New(model Model, clock uint64) *Chip {
	c := &Chip{model: model, clock: clock, hz: 60}
	c.Reset()
	return c
}

// Reset resets the chip as the RES line does. The cycle counter is kept.
func (c *Chip) Reset() {
	*c = Chip{
		PortA: c.PortA, PortB: c.PortB,
		model: c.model, clock: c.clock, hz: c.hz,
		cur: c.cur, now: c.cur, todBase: c.cur,
		irqAt: never,
	}
	c.a.reset()
	c.b.reset()
	c.tod[todHour] = 0x01 // U: the clock runs from reset at 1:00:00.0 AM
}

// SetTOD sets the power line frequency (50 or 60) that clocks the TOD
// counter. CRA bit 7 must match it for correct time.
func (c *Chip) SetTOD(hz int) {
	if hz <= 0 {
		return
	}
	c.todBase, c.todN, c.todNext = c.cur, 0, 0
	c.hz = uint64(hz)
}

// IRQ reports the state of the interrupt output after the last advance.
func (c *Chip) IRQ() bool { return c.irq }

// Flag signals a falling edge on the FLAG pin in cycle, setting ICR bit 4.
func (c *Chip) Flag(cycle uint64) {
	c.Advance(cycle)
	c.pendAdd(IntFlag, c.cur+1)
}

// OutA returns the levels the chip drives on port A. Input bits float high.
func (c *Chip) OutA() byte { return c.pra&c.ddra | ^c.ddra }

// OutB returns the levels the chip drives on port B, including the timer
// outputs on PB6 and PB7. Input bits float high.
func (c *Chip) OutB() byte { return c.portB(0xff) }

func (c *Chip) portB(in byte) byte {
	v := c.prb&c.ddrb | in&^c.ddrb
	for _, o := range [...]struct {
		t   *timer
		bit byte
	}{{&c.a, 0x40}, {&c.b, 0x80}} {
		if o.t.cr&crPBOn == 0 {
			continue
		}
		v &^= o.bit
		due := o.t.zeroDue(c.cur)
		if o.t.cr&crToggle != 0 && o.t.tog != due || // toggle mode
			o.t.cr&crToggle == 0 && due { // pulse mode: the underflow cycle
			v |= o.bit
		}
	}
	return v
}

func (c *Chip) delay() uint64 {
	if c.model == MOS6526 {
		return 1
	}
	return 0
}

// assertAt schedules IRQ to assert at cycle t, or asserts it at once if t
// has been reached.
func (c *Chip) assertAt(t uint64) {
	if t <= c.now {
		c.irq, c.irqAt = true, never
	} else if t < c.irqAt {
		c.irqAt = t
	}
}

// setFlags sets ICR flags that became visible in cycle at.
func (c *Chip) setFlags(bits byte, at uint64) {
	c.flags |= bits
	if c.flags&c.mask != 0 && !c.irq {
		c.assertAt(at + c.delay())
	}
}

// flagAt makes bits visible in cycle at, now or when that cycle comes.
func (c *Chip) flagAt(bits byte, at, target uint64) {
	if at <= target {
		c.setFlags(bits, at)
	} else {
		c.pendAdd(bits, at)
	}
}

func (c *Chip) pendAdd(bits byte, at uint64) {
	if c.pend.bits != 0 && c.pend.at != at {
		c.setFlags(c.pend.bits, c.pend.at)
		c.pend.bits = 0
	}
	c.pend.at = at
	c.pend.bits |= bits
}

// underflows records k underflows of t, the first in cycle first and the
// last in cycle last, for a chip being advanced to target.
func (c *Chip) underflows(t *timer, bit byte, k, first, last, target uint64) {
	if k&1 != 0 {
		t.tog = !t.tog
	}
	t.lastU = last
	// The CPU sees the underflow, and its flag, in the cycle before the
	// reload. Earlier flags need no more than the first, unless the first
	// was raised ahead by flagDue and may have been read since.
	switch {
	case first != t.early:
		c.flagAt(bit, first-1, target)
	case k > 1:
		c.flagAt(bit, last-1, target)
	}
	t.early = 0
}

// counter returns the counter of t as the CPU reads it in the current
// cycle. In the cycle before a reload the counter shows the latch, and a
// timer B counting timer A shows the count of that underflow.
func (c *Chip) counter(t *timer) uint16 {
	if t.zeroDue(c.cur) {
		return t.latch
	}
	if t == &c.b && t.run && t.fromA && c.cur+1 >= t.from && c.a.zeroDue(c.cur) {
		if t.cnt == 0 {
			return t.latch
		}
		return t.cnt - 1
	}
	return t.cnt
}

// flagDue raises the flag of a reload due in the next cycle, as the CPU
// sees it in this one.
func (c *Chip) flagDue(cycle uint64) {
	if c.a.zeroDue(cycle) && c.a.early != cycle+1 {
		c.a.early = cycle + 1
		c.setFlags(IntTimerA, cycle)
		if c.sdrActive && c.sdrN == 15 {
			c.setFlags(IntSP, cycle)
		}
		if c.b.run && c.b.fromA && cycle+1 >= c.b.from && c.b.cnt == 0 {
			c.b.early = cycle + 1
			c.setFlags(IntTimerB, cycle)
		}
	}
	if c.b.zeroDue(cycle) && c.b.early != cycle+1 {
		c.b.early = cycle + 1
		c.setFlags(IntTimerB, cycle)
	}
}

// step runs t through target. A stopped timer costs no call.
func (c *Chip) step(t *timer, bit byte, target uint64) {
	if t.run && t.phi2 {
		c.stepRun(t, bit, min(target, t.until), target)
		if t.until <= target {
			t.run, t.until = false, never
		}
	}
}

// stepRun runs a counting timer through end, for a chip being advanced to
// target. Without an underflow it only subtracts.
func (c *Chip) stepRun(t *timer, bit byte, end, target uint64) {
	s := max(t.from, c.cur+1)
	if s > end {
		return
	}
	if n := end - s + 1; n <= uint64(t.cnt) {
		t.cnt -= uint16(n)
		return
	}
	k, first, last := t.advance(c.cur, end)
	c.underflows(t, bit, k, first, last, target)
}

func (c *Chip) coupled() bool {
	return c.b.run && c.b.fromA || c.sdrActive
}

// advanceCoupled runs timer A underflow by underflow while its underflows
// drive timer B or the serial register.
func (c *Chip) advanceCoupled(target uint64) {
	c.step(&c.b, IntTimerB, target) // a system-clock B is independent of A
	for c.coupled() {
		u := c.a.nextUnderflow(c.cur)
		if u > target {
			break
		}
		// The step of cycle u is the underflow: reload, and stop if one-shot.
		c.a.cnt = c.a.latch
		if c.a.oneShot {
			c.a.run, c.a.until = false, never
		}
		c.cur = u
		early := c.a.early == u
		c.underflows(&c.a, IntTimerA, 1, u, u, target)
		if c.b.run && c.b.fromA && u >= c.b.from {
			if c.b.cnt == 0 {
				c.b.cnt = c.b.latch
				if c.b.oneShot {
					c.b.run, c.b.until = false, never
				}
				c.underflows(&c.b, IntTimerB, 1, u, u, target)
			} else {
				c.b.cnt--
			}
		}
		if c.sdrActive {
			if c.sdrN++; c.sdrN >= 16 {
				c.sdrActive = false
				if !early {
					c.flagAt(IntSP, u-1, target) // with the timer A flag
				}
			}
		}
	}
	c.step(&c.a, IntTimerA, target)
}

// Advance runs the chip up to and including cycle. Cycles at or before the
// last advance are ignored.
func (c *Chip) Advance(cycle uint64) {
	if cycle <= c.cur {
		return
	}
	c.now = cycle
	if c.pend.bits != 0 && c.pend.at <= cycle {
		at, bits := c.pend.at, c.pend.bits
		c.pend.at, c.pend.bits = 0, 0
		c.setFlags(bits, at)
	}
	if cycle >= c.todNext {
		c.advanceTOD(cycle)
	}
	if c.coupled() {
		c.advanceCoupled(cycle)
	} else {
		c.step(&c.a, IntTimerA, cycle)
		c.step(&c.b, IntTimerB, cycle)
	}
	c.cur = cycle
	c.flagDue(cycle)
	if c.irqAt <= cycle {
		c.irq, c.irqAt = true, never
	}
}

// NextEvent advances the chip to cycle and returns the earliest later cycle
// at which IRQ may change by itself: an underflow flag that is unmasked, a
// TOD alarm tick or a scheduled assertion. It may be earlier than the real
// change, never later. It returns math.MaxUint64 if nothing is due, which is
// always the case while IRQ is asserted: only an access releases it.
func (c *Chip) NextEvent(cycle uint64) uint64 {
	c.Advance(cycle)
	if c.irq {
		return never
	}
	next := c.irqAt
	earliest := func(t uint64) { next = min(next, t) }
	if c.pend.bits&c.mask != 0 {
		earliest(c.pend.at)
	}
	need := IntTimerA
	if c.sdrActive {
		need |= IntSP
	}
	if c.b.run && c.b.fromA {
		need |= IntTimerB
	}
	if need&c.mask != 0 {
		if u := c.a.nextUnderflow(c.cur); u != never {
			earliest(max(u-1, c.cur+1))
		}
	}
	if c.mask&IntTimerB != 0 {
		if u := c.b.nextUnderflow(c.cur); u != never {
			earliest(max(u-1, c.cur+1))
		}
	}
	if c.mask&IntAlarm != 0 && !c.todStopped {
		earliest(c.tickTime(c.todN + c.todDiv() - c.pre))
	}
	return next
}

// Read advances to cycle and returns register reg (0..15) as read in that
// cycle.
func (c *Chip) Read(reg byte, cycle uint64) byte {
	c.Advance(cycle)
	switch reg &= 15; reg {
	case regPRA:
		return c.pra&c.ddra | c.in(c.PortA)&^c.ddra
	case regPRB:
		return c.portB(c.in(c.PortB))
	case regDDRA:
		return c.ddra
	case regDDRB:
		return c.ddrb
	case regTALo:
		return byte(c.counter(&c.a))
	case regTAHi:
		return byte(c.counter(&c.a) >> 8)
	case regTBLo:
		return byte(c.counter(&c.b))
	case regTBHi:
		return byte(c.counter(&c.b) >> 8)
	case regTOD10ths, regTODSec, regTODMin, regTODHour:
		return c.readTOD(reg)
	case regSDR:
		return c.sdr
	case regICR:
		v := c.flags
		if v&c.mask != 0 {
			v |= 0x80
		}
		c.flags, c.irq, c.irqAt = 0, false, never
		return v
	case regCRA:
		return c.cr(&c.a)
	default:
		return c.cr(&c.b)
	}
}

func (c *Chip) in(f func() byte) byte {
	if f == nil {
		return 0xff
	}
	return f()
}

func (c *Chip) cr(t *timer) byte {
	v := t.cr &^ crStart
	if t.run && (!t.oneShot || !t.zeroDue(c.cur)) {
		v |= crStart
	}
	return v
}

// Write advances to cycle and writes register reg (0..15) in that cycle.
func (c *Chip) Write(reg, v byte, cycle uint64) {
	c.Advance(cycle)
	c.now = c.cur
	w := c.cur
	switch reg &= 15; reg {
	case regPRA:
		c.pra = v
	case regPRB:
		c.prb = v
	case regDDRA:
		c.ddra = v
	case regDDRB:
		c.ddrb = v
	case regTALo:
		c.a.latch = c.a.latch&0xff00 | uint16(v)
	case regTAHi:
		c.a.latch = c.a.latch&0x00ff | uint16(v)<<8
		if !c.a.run {
			c.a.cnt = c.a.latch
		}
	case regTBLo:
		c.b.latch = c.b.latch&0xff00 | uint16(v)
	case regTBHi:
		c.b.latch = c.b.latch&0x00ff | uint16(v)<<8
		if !c.b.run {
			c.b.cnt = c.b.latch
		}
	case regTOD10ths, regTODSec, regTODMin, regTODHour:
		c.writeTOD(reg, v, w)
	case regSDR:
		c.sdr = v
		if c.a.cr&0x40 != 0 && !c.sdrActive {
			c.sdrActive, c.sdrN = true, 0
		}
	case regICR:
		if v&0x80 != 0 {
			c.mask |= v & 0x1f
		} else {
			c.mask &^= v & 0x1f
		}
		if c.flags&c.mask == 0 {
			c.irq, c.irqAt = false, never
		} else if !c.irq {
			c.assertAt(w + 1 + c.delay())
		}
	case regCRA:
		c.a.control(v, w, false)
		if v&0x40 == 0 {
			c.sdrActive = false
		}
		c.pre = min(c.pre, c.todDiv()-1)
	case regCRB:
		c.b.control(v, w, true)
	}
}
