package mos6526

// TOD register indexes.
const (
	todTenths = iota
	todSec
	todMin
	todHour
)

func bcdInc(v byte) byte {
	if v&0x0f >= 9 {
		return v&0xf0 + 0x10
	}
	return v + 1
}

// todDiv returns the number of power line ticks per tenth of a second:
// CRA bit 7 set selects 50 Hz, clear 60 Hz.
func (c *Chip) todDiv() uint64 {
	if c.a.cr&0x80 != 0 {
		return 5
	}
	return 6
}

// tickTime returns the cycle of power line tick n, the first cycle at which
// n ticks have happened since the base.
func (c *Chip) tickTime(n uint64) uint64 {
	return c.todBase + (n*c.clock+c.hz-1)/c.hz
}

// todIncrement adds one tenth of a second and reports an alarm match.
func (c *Chip) todIncrement() bool {
	t := &c.tod
	if t[todTenths] < 9 {
		t[todTenths]++
	} else {
		t[todTenths] = 0
		if t[todSec] < 0x59 {
			t[todSec] = bcdInc(t[todSec])
		} else {
			t[todSec] = 0
			if t[todMin] < 0x59 {
				t[todMin] = bcdInc(t[todMin])
			} else {
				t[todMin] = 0
				c.incHour()
			}
		}
	}
	return *t == c.alarm
}

// incHour steps the 12-hour BCD hours with the AM/PM flag in bit 7. PM
// toggles when 11 becomes 12.
func (c *Chip) incHour() {
	h, pm := c.tod[todHour]&0x1f, c.tod[todHour]&0x80
	switch h {
	case 0x11:
		h, pm = 0x12, pm^0x80
	case 0x12:
		h = 1
	default:
		h = bcdInc(h)
	}
	c.tod[todHour] = h | pm
}

// advanceTOD runs the clock through cycle. Alarm flags are set at the cycle
// of the tick that caused the match.
func (c *Chip) advanceTOD(cycle uint64) {
	n := (cycle - c.todBase) * c.hz / c.clock
	if n <= c.todN {
		c.todNext = c.tickTime(c.todN + 1)
		return
	}
	c.todNext = 0 // found by the next call, which sees no tick
	if c.todStopped {
		c.todN = n
		return
	}
	div := c.todDiv()
	for t := c.todN + div - c.pre; t <= n; t += div {
		if c.todIncrement() {
			c.setFlags(IntAlarm, c.tickTime(t))
		}
	}
	c.pre = (c.pre + n - c.todN) % div
	c.todN = n
}

// writeTOD handles a write to a TOD or alarm register at cycle w.
func (c *Chip) writeTOD(reg, v byte, w uint64) {
	i := int(reg - regTOD10ths)
	mask := [4]byte{0x0f, 0x7f, 0x7f, 0x9f}[i]
	v &= mask
	if c.b.cr&0x80 != 0 {
		c.alarm[i] = v
		return
	}
	c.tod[i] = v
	switch i {
	case todHour:
		c.todStopped = true // U: the clock also drops its prescaler
		c.pre = 0
	case todTenths:
		if c.todStopped {
			c.todStopped = false
			c.pre = 0
			c.todN = (w - c.todBase) * c.hz / c.clock
			c.todNext = 0
		}
	}
}

// readTOD handles a read of a TOD register: hours latch the clock until the
// tenths are read.
func (c *Chip) readTOD(reg byte) byte {
	i := int(reg - regTOD10ths)
	if i == todHour && !c.latched {
		c.latch = c.tod
		c.latched = true
	}
	v := c.tod[i]
	if c.latched {
		v = c.latch[i]
	}
	if i == todTenths {
		c.latched = false
	}
	return v
}
