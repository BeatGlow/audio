package mos6526

import "testing"

// benchChip returns a 6526 at the PAL clock with timer A running continuously
// from latch la, timer B from latch lb with control crb, and mask unmasked.
func benchChip(la, lb uint16, crb, mask byte) *Chip {
	c := New(MOS6526, palClock)
	c.SetTOD(50)
	setLatch(c, regTALo, la, 1)
	setLatch(c, regTBLo, lb, 1)
	c.Write(regICR, 0x80|mask, 2)
	c.Write(regCRA, 0x91, 3) // start, force load, continuous, TOD 50 Hz
	c.Write(regCRB, crb, 3)
	return c
}

// serve follows NextEvent like the machine does and acknowledges each IRQ
// with an ICR read a few cycles after it asserts. It returns the cycle
// reached.
func serve(c *Chip, cycle, until uint64) uint64 {
	for cycle < until {
		nx := c.NextEvent(cycle)
		if nx == never {
			nx = cycle + 1
		}
		cycle = nx
		c.Advance(cycle)
		if c.IRQ() {
			cycle += 7
			c.Read(regICR, cycle)
		}
	}
	return cycle
}

func benchServe(b *testing.B, c *Chip, span uint64) {
	cycle := uint64(10)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cycle = serve(c, cycle, cycle+span)
	}
	b.ReportMetric(float64(span)*float64(b.N)/b.Elapsed().Seconds(), "cycles/s")
}

// BenchmarkIRQTimerA serves a timer A IRQ every 64 cycles.
func BenchmarkIRQTimerA(b *testing.B) {
	benchServe(b, benchChip(63, 0xffff, 0, IntTimerA), palClock/10)
}

// BenchmarkIRQTimerAB serves timer A and B IRQs, both on the system clock.
func BenchmarkIRQTimerAB(b *testing.B) {
	benchServe(b, benchChip(63, 100, 0x11, IntTimerA|IntTimerB), palClock/10)
}

// BenchmarkIRQTimerBCountsA serves timer B IRQs while B counts timer A
// underflows, which runs A underflow by underflow.
func BenchmarkIRQTimerBCountsA(b *testing.B) {
	benchServe(b, benchChip(15, 7, 0x51, IntTimerB), palClock/10)
}

// BenchmarkIRQFrame serves one timer A IRQ per PAL frame, the usual player
// setup.
func BenchmarkIRQFrame(b *testing.B) {
	benchServe(b, benchChip(19655, 0xffff, 0, IntTimerA), palClock)
}

// BenchmarkTODAlarm follows the TOD ticks with the alarm unmasked and the
// timers masked. The alarm does not match.
func BenchmarkTODAlarm(b *testing.B) {
	c := benchChip(63, 0xffff, 0, IntAlarm)
	c.Write(regCRB, 0x80, 4) // alarm registers
	for i, v := range []byte{0x01, 0, 0, 0} {
		c.Write(regTOD10ths+byte(3-i), v, 4)
	}
	c.Write(regCRB, 0x00, 4)
	benchServe(b, c, palClock)
}

// BenchmarkCatchUp advances a chip with both timers underflowing often
// across long gaps, without any IRQ masked in.
func BenchmarkCatchUp(b *testing.B) {
	c := benchChip(63, 200, 0x11, 0)
	cycle := uint64(10)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cycle += 100000
		c.Advance(cycle)
	}
	b.ReportMetric(100000*float64(b.N)/b.Elapsed().Seconds(), "cycles/s")
}

// BenchmarkCatchUpCoupled is BenchmarkCatchUp with timer B counting A.
func BenchmarkCatchUpCoupled(b *testing.B) {
	c := benchChip(63, 200, 0x51, 0)
	cycle := uint64(10)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cycle += 10000
		c.Advance(cycle)
	}
	b.ReportMetric(10000*float64(b.N)/b.Elapsed().Seconds(), "cycles/s")
}

// BenchmarkRegisters polls the timer and TOD registers and writes the
// port, one access every 4 cycles, with NextEvent after each as the machine
// does.
func BenchmarkRegisters(b *testing.B) {
	c := benchChip(19655, 0xffff, 0x11, IntTimerA)
	regs := [...]byte{regTALo, regTAHi, regTBLo, regTOD10ths, regPRA, regICR, regTODSec, regTBHi}
	cycle := uint64(10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		cycle += 4
		if r := regs[i&7]; r == regPRA {
			c.Write(r, byte(i), cycle)
		} else {
			c.Read(r, cycle)
		}
		c.NextEvent(cycle)
	}
}
