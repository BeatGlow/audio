package vic

import (
	"math"
	"testing"
)

// benchChip returns a PAL chip with a raster IRQ at line $40 unmasked. den
// turns the display on (bad lines with YSCROLL 3); sprites enables all eight
// sprites, four of them Y expanded.
func benchChip(den, sprites bool) *Chip {
	c := New(PAL6569)
	c.Write(regRaster, 0x40, 0)
	ctrl := byte(0x03)
	if den {
		ctrl |= 0x10
	}
	c.Write(regCtrl1, ctrl, 0)
	if sprites {
		for k := byte(0); k < 8; k++ {
			c.Write(2*k+1, 0x38+24*k, 0)
		}
		c.Write(regYExp, 0xaa, 0)
		c.Write(regEnable, 0xff, 0)
	}
	c.Write(regMask, 0x01, 0)
	return c
}

// follow runs the chip the way the machine does: jump to NextEvent, sample
// BA and IRQ there, and acknowledge a raster IRQ a few cycles after it
// asserts. A CPU stalled by BA also waits for the next event.
func follow(c *Chip, cycle, until uint64) uint64 {
	for cycle < until {
		nx := c.NextEvent(cycle)
		if nx == math.MaxUint64 {
			nx = until
		}
		cycle = nx
		if !c.BA(cycle) && c.IRQ() {
			cycle += 7
			c.Write(regIRQ, 0x0f, cycle)
		}
	}
	return cycle
}

func benchFollow(b *testing.B, c *Chip) {
	const span = 10 * FrameCyclesPAL
	cycle := uint64(1)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cycle = follow(c, cycle, cycle+span)
	}
	b.ReportMetric(span*float64(b.N)/b.Elapsed().Seconds(), "cycles/s")
}

// BenchmarkFollowIdle has the display off and no sprites: only the raster
// IRQ.
func BenchmarkFollowIdle(b *testing.B) { benchFollow(b, benchChip(false, false)) }

// BenchmarkFollowBadLines adds bad lines.
func BenchmarkFollowBadLines(b *testing.B) { benchFollow(b, benchChip(true, false)) }

// BenchmarkFollowSprites adds bad lines and sprite DMA.
func BenchmarkFollowSprites(b *testing.B) { benchFollow(b, benchChip(true, true)) }

// BenchmarkBAEveryCycle asks BA in every cycle of a frame with bad lines and
// sprites, as a CPU stalled on every read would.
func BenchmarkBAEveryCycle(b *testing.B) {
	c := benchChip(true, true)
	cycle := uint64(1)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cycle++
		c.BA(cycle)
	}
}

// BenchmarkRegisters reads the raster and IRQ registers and writes the
// border colour, one access every 4 cycles, with NextEvent after each as
// the machine does.
func BenchmarkRegisters(b *testing.B) {
	c := benchChip(true, false)
	cycle := uint64(1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		cycle += 4
		switch i & 3 {
		case 0:
			c.Read(regRaster, cycle)
		case 1:
			c.Read(regCtrl1, cycle)
		case 2:
			c.Read(regIRQ, cycle)
		default:
			c.Write(0x20, byte(i), cycle)
		}
		c.NextEvent(cycle)
	}
}
