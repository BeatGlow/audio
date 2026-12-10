package mos6526

// Control register bits shared by CRA and CRB.
const (
	crStart   = 1 << 0
	crPBOn    = 1 << 1
	crToggle  = 1 << 2
	crOneShot = 1 << 3
	crLoad    = 1 << 4
)

// timer is one of the two 16-bit down counters.
//
// The counter value is the value after the steps of the cycle the chip is
// advanced to.
type timer struct {
	cnt, latch uint16
	cr         byte
	run        bool   // start bit
	oneShot    bool   // one-shot mode
	phi2       bool   // counts system clock cycles
	fromA      bool   // timer B only: counts underflows of timer A
	from       uint64 // first cycle that counts, valid while run
	until      uint64 // last cycle that counts after a stop, or never
	tog        bool   // PB6/PB7 toggle output
	lastU      uint64 // cycle of the last underflow, never if none
	early      uint64 // reload cycle whose flag was raised a cycle ahead, or 0
}

func (t *timer) reset() {
	*t = timer{cnt: 0xffff, latch: 0xffff, phi2: true, lastU: never, until: never}
}

// control applies a write of v to the control register in cycle w.
func (t *timer) control(v byte, w uint64, isB bool) {
	t.cr = v &^ crLoad
	t.oneShot = v&crOneShot != 0
	if isB {
		src := v >> 5 & 3
		t.phi2 = src == 0
		t.fromA = src >= 2 // 3 counts A while CNT is high, which is always
	} else {
		t.phi2 = v&0x20 == 0
	}
	start := v&crStart != 0
	load := v&crLoad != 0
	switch {
	case start && !t.run:
		t.from, t.until = w+3, never
		t.tog = true // datasheet: toggle output is set high on start
	case start:
		t.until = never // a restart cancels a pending stop
	case t.run && !load && t.phi2:
		// A stopped timer still counts in the two cycles after the write.
		t.until = min(t.until, w+2)
		start = true
	}
	t.run = start
	if load {
		// U: the load shows in w+2 and the cycle after it does
		// not count. The counter takes the latch at once here, so a read
		// in w+1 sees the latch instead of the old value; a 6510 read of
		// the counter cannot come that early after a CRx write.
		t.cnt = t.latch
		if t.run {
			t.from = max(t.from, w+4)
		}
	}
}

// zeroDue reports whether a system-clock timer advanced through cycle c
// holds 0 and reloads in c+1. That step from 1 to 0 is the underflow as the
// CPU sees it: the counter reads the latch and the ICR flag is set in c.
func (t *timer) zeroDue(c uint64) bool {
	return t.run && t.phi2 && t.cnt == 0 && t.from <= c+1 && c+1 <= t.until
}

// advance runs a system-clock timer through cycle c, given that it has
// been run through cur. It returns the number of underflows and the cycles
// of the first and last. The counter is exact for any distance.
func (t *timer) advance(cur, c uint64) (k, first, last uint64) {
	s := max(t.from, cur+1)
	if !t.run || !t.phi2 || s > c {
		return
	}
	if n := c - s + 1; n <= uint64(t.cnt) {
		t.cnt -= uint16(n)
		return
	}
	first = s + uint64(t.cnt)
	t.cnt = t.latch
	if t.oneShot {
		t.run, t.until = false, never
		return 1, first, first
	}
	p := uint64(t.latch) + 1
	extra := (c - first) / p
	last = first + extra*p
	t.cnt = t.latch - uint16(c-last)
	return 1 + extra, first, last
}

// nextUnderflow returns the cycle of the next underflow of a running
// system-clock timer, or never.
func (t *timer) nextUnderflow(cur uint64) uint64 {
	if !t.run || !t.phi2 {
		return never
	}
	if u := max(t.from, cur+1) + uint64(t.cnt); u <= t.until {
		return u
	}
	return never
}
