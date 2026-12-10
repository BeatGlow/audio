package opl

// ClockHz is the master clock (phi M) of the chip in Hz. The YM3526 and
// YM3812 datasheets give 3.58 MHz; boards drive it from an NTSC colour
// burst crystal, 315/88 MHz. One native sample takes 72 clocks, so
// ClockHz/72 is [RateHz].
const ClockHz float64 = 157500000.0 / 44

// Timer tick lengths in master clock cycles. The YM3812 application manual
// (3-1-2) gives the overflow time as (256-N) * 0.08 ms for timer 1 and
// (256-N) * 0.32 ms for timer 2 at a 3.6 MHz master clock: 288 and 1152
// clocks, four and sixteen native samples.
const (
	Timer1Tick uint64 = 288
	Timer2Tick uint64 = 1152
)

// Register $04 bits (YM3812 datasheet, "Register Map").
const (
	ctlStart1 = 0x01 // ST1
	ctlStart2 = 0x02 // ST2
	ctlMask2  = 0x20 // MASK T2
	ctlMask1  = 0x40 // MASK T1
	ctlReset  = 0x80 // RST: IRQ reset
)

// Status is the value of the chip's status register, a set of flag bits.
// [Timers.Status] gives the timer flags and [Chip.Status] the others; OR
// the two for the full register.
type Status uint8

// Timer status register bits (YM3812 datasheet, "Status Registers"). IRQ is
// shared with the Y8950 ADPCM flags.
const (
	StatusT2  Status = 0x20 // FLAG T2
	StatusT1  Status = 0x40 // FLAG T1
	StatusIRQ Status = 0x80 // IRQ
)

// timer is one 8-bit preset counter.
type timer struct {
	tick    uint64 // clocks per count
	preset  uint8  // register $02 or $03
	running bool
	masked  bool
	flag    bool
	next    uint64 // clock of the next overflow while running
}

// period is the number of ticks from a load to the overflow.
func (t *timer) period() uint64 { return 256 - uint64(t.preset) }

// advance brings the timer to clock: every overflow up to it sets the flag,
// unless the timer is masked, and reloads the preset.
func (t *timer) advance(clock uint64) {
	if !t.running {
		return
	}
	if clock < t.next {
		return
	}
	if !t.masked {
		t.flag = true
	}
	p := t.period() * t.tick
	t.next += ((clock-t.next)/p + 1) * p
}

// Timers models timer 1, timer 2 and the status register on a timeline of
// master clock cycles. It holds no sound state; the times passed to its
// methods must not go back.
//
// Each timer is an 8-bit counter that is loaded with its preset when it is
// started, counts once per tick and sets its flag when it overflows past
// 255, then reloads the preset and counts on. A timer of preset N therefore
// overflows every 256-N ticks, the datasheet range of 1 to 256 ticks.
// The status register reads IRQ in bit 7, FLAG T1 in bit 6 and FLAG T2 in
// bit 5 (YM3812 datasheet, "Status Registers"); IRQ is set while either
// flag is. Status returns only these bits; [Chip.Status] gives the others.
//
// Register $04 follows the YM3812 application manual (3-1-2 iii and 3-5):
//   - A write with RST set clears both flags and IRQ; its other bits are
//     ignored.
//   - A mask holds its flag at 0: setting it clears the flag, and an
//     overflow while it is set leaves the flag clear. The timer keeps
//     counting.
//   - Clearing ST stops the counter; setting it loads the preset and starts
//     counting. An overflow sets the flag and reloads the preset, so a
//     preset written while the timer runs is taken at the next overflow.
//
// The manual leaves three details open. These are our choices. VGM renders
// of ymfm, MAME fmopl, Nuked OPL3 and AdLibEmu show no timer overflow (a
// running timer 1 with CSM set keys on no sound), so no reference confirms
// or contradicts them:
//   - A started timer first overflows 256-N whole ticks after the write
//     that starts it: there is no tick grid shared with the chip reset (C:
//     the manual gives no tick phase, and counting from the write gives
//     every start the same delay).
//   - Only a change of ST from 0 to 1 loads the preset. A write of $04
//     with ST already 1 leaves the count running (C: a driver can then
//     change a mask or the other timer without restarting this one).
//   - A flag that was set before its mask stays clear when the mask is
//     lifted (C: setting the mask clears the flag, and nothing keeps it).
type Timers struct {
	t [2]timer
}

// NewTimers returns the timers after a chip reset: stopped, unmasked, with
// presets of 0 and no flags.
func NewTimers() Timers {
	return Timers{t: [2]timer{{tick: Timer1Tick}, {tick: Timer2Tick}}}
}

// Write applies a write of value to register address at clock. Registers
// other than $02, $03 and $04 are ignored.
func (ts *Timers) Write(address, value uint8, clock uint64) {
	t1, t2 := &ts.t[0], &ts.t[1]
	t1.advance(clock)
	t2.advance(clock)
	switch address {
	case 0x02:
		t1.preset = value
	case 0x03:
		t2.preset = value
	case 0x04:
		if value&ctlReset != 0 {
			t1.flag, t2.flag = false, false
			return
		}
		t1.control(value&ctlStart1 != 0, value&ctlMask1 != 0, clock)
		t2.control(value&ctlStart2 != 0, value&ctlMask2 != 0, clock)
	}
}

func (t *timer) control(start, mask bool, clock uint64) {
	t.masked = mask
	if mask {
		t.flag = false
	}
	if start && !t.running {
		t.next = clock + t.period()*t.tick
	}
	t.running = start
}

// Status returns the status register at clock.
func (ts *Timers) Status(clock uint64) Status {
	var s Status
	for i := range ts.t {
		ts.t[i].advance(clock)
	}
	if ts.t[0].flag {
		s |= StatusT1 | StatusIRQ
	}
	if ts.t[1].flag {
		s |= StatusT2 | StatusIRQ
	}
	return s
}

// NextIRQ returns the first clock at or after clock at which the IRQ output
// goes active, and false when it is active already or no running, unmasked
// timer will set it.
func (ts *Timers) NextIRQ(clock uint64) (uint64, bool) {
	if ts.Status(clock)&StatusIRQ != 0 {
		return 0, false
	}
	var at uint64
	found := false
	for i := range ts.t {
		t := &ts.t[i]
		if !t.running || t.masked {
			continue
		}
		if !found || t.next < at {
			at, found = t.next, true
		}
	}
	return at, found
}
