// Package vic models the timing side of the MOS 6567/6569 VIC-II video
// chip for cycle-exact C64 playback: the raster counter, the raster
// interrupt and the bus stealing (BA) of bad lines and sprite DMA. It draws
// nothing.
//
// The chip never runs ahead of its caller. Every access names the bus cycle
// it happens in, and the chip catches up to that cycle first. Idle stretches
// cost no per-cycle work: the raster position, the raster IRQ and the bad
// line state follow from cycle numbers by arithmetic, and only the sprite DMA
// state is stepped, once per line and only while a sprite is enabled or still
// in DMA.
//
// The package does not depend on the CPU. A glue layer maps the registers,
// calls [Chip.NextEvent] to schedule itself, and drives the CPU's IRQ and RDY
// lines from [Chip.IRQ] and [Chip.BA].
//
// Cycle numbers are absolute and start at 0 at the first cycle of raster
// line 0. Inside a line the documentation counts cycles from 1; this package
// calls the same cycle "column" cycle-1 where it needs a 0-based index.
//
// Source for all timing: Christian Bauer, "The MOS 6567/6569 video
// controller (VIC-II) and its application in the Commodore 64", sections
// 3.5 (bad lines), 3.6.3 (timing of a raster line), 3.7.2 (VC/RC rules),
// 3.8.1 (sprite DMA rules) and 3.12 (interrupts). It was used as a
// description only.
package vic

import (
	"math"
	"math/bits"
)

// Model selects the chip variant.
type Model int

// Chip variants.
const (
	PAL6569      Model = iota // 63 cycles, 312 lines
	NTSC6567R8                // 65 cycles, 263 lines
	NTSC6567R56A              // 64 cycles, 262 lines
)

// Lines and cycles per line (Bauer 3.4 and 3.6.3).
const (
	CyclesPerLinePAL     = 63
	LinesPAL             = 312
	CyclesPerLineNTSC    = 65
	LinesNTSC            = 263
	CyclesPerLineOldNTSC = 64
	LinesOldNTSC         = 262
	FrameCyclesPAL       = CyclesPerLinePAL * LinesPAL
	FrameCyclesNTSC      = CyclesPerLineNTSC * LinesNTSC
	FrameCyclesOldNTSC   = CyclesPerLineOldNTSC * LinesOldNTSC
)

// Fixed positions inside a line, as 0-based columns (documented cycle - 1).
const (
	// Bad line: BA is low in cycles 12-54 (Bauer 3.7.2 rule 3), the 40
	// c-accesses take cycles 15-54.
	badFirstCol = 11
	badEndCol   = 54 // first column with BA high again

	// Sprite DMA rules (Bauer 3.8.1): MCBASE advances in cycles 15 and 16,
	// the expansion flip flop toggles in cycle 55, the DMA-on check runs in
	// cycles 55 and 56.
	colSprite16 = 15
	colSprite55 = 54
	colSprite56 = 55

	firstBadLine = 0x30
	lastBadLine  = 0xf7
)

// Register numbers used here.
const (
	regCtrl1  = 0x11
	regRaster = 0x12
	regEnable = 0x15
	regYExp   = 0x17
	regIRQ    = 0x19
	regMask   = 0x1a
)

// timing holds the per-model constants.
type timing struct {
	cpl, lines int
	frame      uint64
	// spriteMask[col] has bit k set when the BA window of sprite k covers
	// that column (3 cycles before its first s-access to its last one).
	spriteMask []uint8
	// edges[dma] has bit col set when BA of a sprite in dma changes at that
	// column. Bits 0-63 are in edges[dma][0], bit 64 in edges[dma][1].
	edges [256][2]uint64
	// recip is ceil(2^32/cpl), for division by cpl without a divide.
	recip uint64
}

// newTiming builds a model. p0 is the cycle of the p-access of sprite 0 in
// the diagrams of Bauer 3.6.3 (58, 59 and 60 for 6569, 6567R56A and 6567R8).
// Sprites 0-2 follow every 2 cycles; sprites 3-7 sit in cycles 1, 3, 5, 7, 9
// of the next line on all three chips. Each sprite owns two cycles: the
// p-access in the first phase of the first one, then three s-accesses, two of
// them in second phases. BA goes low 3 cycles before the first of those.
func newTiming(cpl, lines, p0 int) *timing {
	t := &timing{cpl: cpl, lines: lines, frame: uint64(cpl * lines), spriteMask: make([]uint8, cpl)}
	t.recip = (1<<32 + uint64(cpl) - 1) / uint64(cpl)
	for k := 0; k < 8; k++ {
		n := p0 + 2*k // 1-based cycle of the p-access
		if k >= 3 {
			n = 1 + 2*(k-3)
		}
		for cyc := n - 3; cyc <= n+1; cyc++ {
			col := ((cyc-1)%cpl + cpl) % cpl
			t.spriteMask[col] |= 1 << k
		}
	}
	for col := 0; col < cpl; col++ {
		change := t.spriteMask[col] ^ t.spriteMask[(col+cpl-1)%cpl]
		for dma := 0; dma < 256; dma++ {
			if change&uint8(dma) != 0 {
				t.edges[dma][col>>6] |= 1 << (col & 63)
			}
		}
	}
	return t
}

// split returns the line and column of a position inside a frame.
func (t *timing) split(pos uint64) (line uint64, col int) {
	line = pos * t.recip >> 32
	return line, int(pos - line*uint64(t.cpl))
}

// nextEdge returns the first column at or after from where BA of a sprite
// in dma changes, or -1.
func (t *timing) nextEdge(dma uint8, from int) int {
	e := &t.edges[dma]
	if from < 64 {
		if w := e[0] >> uint(from); w != 0 {
			return from + bits.TrailingZeros64(w)
		}
		from = 64
	}
	if w := e[1] >> uint(from-64); w != 0 {
		return from + bits.TrailingZeros64(w)
	}
	return -1
}

var timings = [...]*timing{
	PAL6569:      newTiming(CyclesPerLinePAL, LinesPAL, 58),
	NTSC6567R8:   newTiming(CyclesPerLineNTSC, LinesNTSC, 60),
	NTSC6567R56A: newTiming(CyclesPerLineOldNTSC, LinesOldNTSC, 59),
}

// CyclesPerLine returns the length of a raster line in cycles.
func (m Model) CyclesPerLine() int { return timings[m].cpl }

// Lines returns the number of raster lines per frame.
func (m Model) Lines() int { return timings[m].lines }

// FrameCycles returns the length of a frame in cycles.
func (m Model) FrameCycles() int { return timings[m].cpl * timings[m].lines }

// Chip is one VIC-II.
type Chip struct {
	model Model
	t     *timing

	now  uint64 // cycle the state is valid for; events up to it are done
	regs [64]byte

	frameStart uint64 // first cycle of the frame holding now
	rasterNext uint64 // next cycle after now the raster compare turns true
	spriteNext uint64 // next sprite DMA event after the last one run

	latch, mask byte // IRQ latch ($19) and mask ($1A), low 4 bits
	cmp         int  // raster compare value, 9 bits

	denLatch bool // DEN was set in some cycle of line $30 this frame

	// YSCROLL is read by the bad line condition at the start of a cycle, so
	// a write in cycle w counts from w+1.
	ys, ysOld byte
	ysFrom    uint64

	// Sprite DMA state (Bauer 3.8.1).
	dma    uint8 // DMA on, per sprite
	ff     uint8 // expansion flip flop, per sprite
	mcbase [8]byte
}

// New returns a chip of the given model, reset.
func New(model Model) *Chip {
	c := &Chip{model: model, t: timings[model]}
	c.Reset()
	return c
}

// Model returns the chip model.
func (c *Chip) Model() Model { return c.model }

// Reset puts the chip in its power-on state at cycle 0, the first cycle of
// raster line 0.
func (c *Chip) Reset() {
	*c = Chip{model: c.model, t: c.t}
	c.rasterNext = c.nextRasterIRQ()
}

// rasterNow returns the raster counter in the cycle the chip is at. It is
// incremented in the first cycle of a line, but in line 0 one cycle later, so
// in cycle 1 of line 0 it still holds the last line (Bauer 3.6.3).
func (c *Chip) rasterNow() int {
	pos := c.now - c.frameStart
	if pos == 0 {
		return c.t.lines - 1
	}
	line, _ := c.t.split(pos)
	return int(line)
}

// nextRasterIRQ returns the first cycle after c.now in which the raster
// compare turns true. The test runs in the first cycle of the line, in the
// second for line 0 (Bauer 3.12). It returns math.MaxUint64 if the compare
// value is beyond the last line.
func (c *Chip) nextRasterIRQ() uint64 {
	if c.cmp >= c.t.lines {
		return math.MaxUint64
	}
	p := uint64(c.cmp * c.t.cpl)
	if c.cmp == 0 {
		p++
	}
	t := c.frameStart + p
	if t <= c.now {
		t += c.t.frame
	}
	return t
}

func (c *Chip) den() bool { return c.regs[regCtrl1]&0x10 != 0 }

// Advance runs the chip up to and including the given cycle. Going back in
// time does nothing.
func (c *Chip) Advance(cycle uint64) {
	if cycle <= c.now {
		return
	}
	t := c.t

	// DEN latch: cleared with each new frame, set if DEN is on in any
	// cycle of line $30.
	lo := c.now - c.frameStart + 1
	if cycle-c.frameStart >= t.frame {
		c.denLatch = false
		lo = 0
		c.frameStart = cycle - cycle%t.frame
	}
	if !c.denLatch && c.den() {
		posTo := cycle - c.frameStart
		if posTo >= uint64(firstBadLine*t.cpl) && lo < uint64((firstBadLine+1)*t.cpl) {
			c.denLatch = true
		}
	}

	if cycle >= c.spriteNext && (c.regs[regEnable] != 0 || c.dma != 0) {
		c.stepSprites(cycle)
	}
	c.now = cycle

	// Raster IRQ: the latch is set on the cycle the compare turns true.
	if c.rasterNext <= cycle {
		c.latch |= 1
		c.rasterNext = c.nextRasterIRQ()
	}
}

// stepSprites runs the sprite DMA events in cycles (c.now, to].
func (c *Chip) stepSprites(to uint64) {
	cpl := uint64(c.t.cpl)
	for l := c.now / cpl; l <= to/cpl; l++ {
		base := l * cpl
		raster := int(l % uint64(c.t.lines))
		for _, col := range [...]int{colSprite16, colSprite55, colSprite56} {
			at := base + uint64(col)
			if at <= c.now {
				continue
			}
			if at > to {
				break
			}
			switch col {
			case colSprite16:
				c.spriteEnd16()
			case colSprite55:
				c.spriteFlipFlops()
				c.spriteCheck(raster)
			default:
				c.spriteCheck(raster)
			}
		}
		if c.regs[regEnable] == 0 && c.dma == 0 {
			break
		}
	}
	c.spriteNext = c.nextSpriteEvent(to)
}

// nextSpriteEvent returns the first cycle after cycle, in the frame starting
// at frameStart, that has a sprite DMA event.
func (c *Chip) nextSpriteEvent(cycle uint64) uint64 {
	line, col := c.t.split(cycle - c.frameStart)
	base := c.frameStart + line*uint64(c.t.cpl)
	switch {
	case col < colSprite16:
		return base + colSprite16
	case col < colSprite55:
		return base + colSprite55
	case col < colSprite56:
		return base + colSprite56
	}
	return base + uint64(c.t.cpl) + colSprite16
}

// ffSet reports whether sprite k's expansion flip flop is set. It is set
// whenever the sprite is not Y expanded.
func (c *Chip) ffSet(k uint) bool {
	return c.ff>>k&1 != 0 || c.regs[regYExp]>>k&1 == 0
}

// spriteEnd16 is rules 7 and 8 of Bauer 3.8.1 (cycles 15 and 16): MCBASE
// advances by 3 if the flip flop is set, and DMA ends at 63.
func (c *Chip) spriteEnd16() {
	for d := c.dma; d != 0; d &= d - 1 {
		k := uint(bits.TrailingZeros8(d))
		if c.ffSet(k) {
			c.mcbase[k] += 3
		}
		if c.mcbase[k] == 63 {
			c.dma &^= 1 << k
		}
	}
}

// spriteFlipFlops is rule 2 (cycle 55): the flip flop of a Y expanded sprite
// toggles; without expansion it stays set.
func (c *Chip) spriteFlipFlops() {
	y := c.regs[regYExp]
	c.ff = (c.ff ^ y) | ^y
}

// spriteCheck is rule 3 (cycles 55 and 56): DMA starts for an enabled sprite
// whose Y matches the low 8 bits of the raster counter.
func (c *Chip) spriteCheck(raster int) {
	for w := c.regs[regEnable] &^ c.dma; w != 0; w &= w - 1 {
		k := uint(bits.TrailingZeros8(w))
		if c.regs[2*k+1] != byte(raster) {
			continue
		}
		c.dma |= 1 << k
		c.mcbase[k] = 0
		if c.regs[regYExp]>>k&1 != 0 {
			c.ff &^= 1 << k
		} else {
			c.ff |= 1 << k
		}
	}
}

// ysAt returns the YSCROLL the bad line condition sees in the given cycle.
func (c *Chip) ysAt(cycle uint64) byte {
	if cycle < c.ysFrom {
		return c.ysOld
	}
	return c.ys
}

// badLineAt reports the bad line condition in the given cycle (Bauer 3.5).
func (c *Chip) badLineAt(cycle uint64, raster int) bool {
	return c.denLatch && raster >= firstBadLine && raster <= lastBadLine &&
		byte(raster&7) == c.ysAt(cycle)
}

// baLow computes BA for the cycle the chip is at.
func (c *Chip) baLow() bool {
	if !c.denLatch && c.dma == 0 {
		return false
	}
	line, col := c.t.split(c.now - c.frameStart)
	if col >= badFirstCol && col < badEndCol && c.badLineAt(c.now, int(line)) {
		return true
	}
	return c.dma&c.t.spriteMask[col] != 0
}

// BA reports whether BA is low in the given cycle, that is whether the CPU
// is stalled on reads. The chip advances to that cycle. Writes still pass
// during the first 3 low cycles; the CPU handles that.
func (c *Chip) BA(cycle uint64) bool {
	c.Advance(cycle)
	return c.baLow()
}

// IRQ reports the state of the IRQ line at the cycle the chip has reached.
// It is low-active in hardware; true here means an interrupt is pending.
func (c *Chip) IRQ() bool { return c.latch&c.mask != 0 }

// Read returns register reg (0..63) in the given cycle.
func (c *Chip) Read(reg byte, cycle uint64) byte {
	c.Advance(cycle)
	reg &= 63
	switch {
	case reg == regCtrl1:
		r := c.rasterNow()
		return c.regs[reg]&0x7f | byte(r>>8)<<7
	case reg == regRaster:
		return byte(c.rasterNow())
	case reg == 0x13 || reg == 0x14 || reg == 0x1e || reg == 0x1f:
		return 0 // light pen and collisions are not modelled
	case reg == regIRQ:
		v := c.latch | 0x70
		if c.IRQ() {
			v |= 0x80
		}
		return v
	case reg == regMask:
		return c.mask | 0xf0
	case reg == 0x16:
		return c.regs[reg] | 0xc0
	case reg == 0x18:
		return c.regs[reg] | 0x01
	case reg >= 0x20 && reg <= 0x2e:
		return c.regs[reg] | 0xf0
	case reg > 0x2e:
		return 0xff
	}
	return c.regs[reg]
}

// Write stores v in register reg (0..63) in the given cycle. The glue must
// ask [Chip.NextEvent] again afterwards if [Scheduled] reports reg.
func (c *Chip) Write(reg byte, v byte, cycle uint64) {
	c.Advance(cycle)
	reg &= 63
	switch {
	case reg == regCtrl1 || reg == regRaster:
		raster := c.rasterNow()
		before := raster == c.cmp
		c.regs[reg] = v
		if reg == regCtrl1 {
			if c.ys != v&7 {
				c.ysOld, c.ys, c.ysFrom = c.ysAt(c.now), v&7, c.now+1
			}
			if v&0x10 != 0 && raster == firstBadLine {
				c.denLatch = true
			}
		}
		c.cmp = int(c.regs[regRaster]) | int(c.regs[regCtrl1]&0x80)<<1
		// A compare that becomes true now raises the IRQ at once. The
		// test of Bauer 3.12 runs once per line; the immediate trigger is
		// the behavior of the chip as tested by emulator suites.
		if !before && raster == c.cmp {
			c.latch |= 1
		}
		c.rasterNext = c.nextRasterIRQ()
	case reg == regIRQ:
		c.latch &^= v & 0x0f
	case reg == regMask:
		c.mask = v & 0x0f
	case reg == 0x13 || reg == 0x14 || reg == 0x1e || reg == 0x1f || reg > 0x2e:
		// read-only or unused
	default:
		c.regs[reg] = v
	}
}

// scheduled marks the registers whose writes can change IRQ, BA or the
// result of NextEvent: the sprite Y positions, control 1, the raster
// compare, sprite enable and Y expansion, the IRQ latch and the IRQ mask.
var scheduled = func() (r [64]bool) {
	for k := 0; k < 8; k++ {
		r[2*k+1] = true
	}
	for _, reg := range []int{regCtrl1, regRaster, regEnable, regYExp, regIRQ, regMask} {
		r[reg] = true
	}
	return r
}()

// Scheduled reports whether a write of register reg (0..63) can change IRQ,
// BA or NextEvent. After any other write the glue need not ask NextEvent
// again.
func Scheduled(reg byte) bool { return scheduled[reg&63] }

// NextEvent returns the earliest cycle after the given one in which IRQ or BA
// may change, assuming no register is written meanwhile. It may be early,
// never late. After a Write of a [Scheduled] register the glue must call it
// again. It returns math.MaxUint64 if nothing is scheduled.
func (c *Chip) NextEvent(cycle uint64) uint64 {
	c.Advance(cycle)
	best := uint64(math.MaxUint64)
	t := c.t
	cpl := uint64(t.cpl)

	// A raster compare matters only while the latch bit is clear.
	if c.mask&1 != 0 && c.latch&1 == 0 {
		best = c.rasterNext
	}
	if c.ysFrom > c.now {
		best = min(best, c.ysFrom)
	}

	line, col := t.split(c.now - c.frameStart)
	absLine := c.frameStart/cpl + line

	// Bad lines.
	if col >= badFirstCol && col < badEndCol && c.badLineAt(c.now, c.rasterNow()) {
		best = min(best, absLine*cpl+badEndCol)
	} else if c.denLatch || c.den() {
		s := absLine
		if col >= badFirstCol {
			s++
		}
		rs := int(s % uint64(t.lines))
		r := max(rs, firstBadLine)
		r += (int(c.ys) - r&7) & 7
		if r <= lastBadLine {
			s += uint64(r - rs)
		} else {
			s += uint64(t.lines-rs) + uint64(firstBadLine) + uint64(c.ys)
		}
		best = min(best, s*cpl+badFirstCol)
	}

	// Sprites: BA edges of the sprites in DMA, and the DMA checks of
	// enabled sprites that may start.
	if c.dma != 0 {
		if e := t.nextEdge(c.dma, col+1); e >= 0 {
			best = min(best, absLine*cpl+uint64(e))
		} else {
			best = min(best, (absLine+1)*cpl+uint64(t.nextEdge(c.dma, 0)))
		}
	}
	if wait := c.regs[regEnable] &^ c.dma; wait != 0 {
		best = min(best, c.nextDMACheck(wait, absLine, col))
	}
	return best
}

// nextDMACheck returns the first cycle after now in which the DMA check of
// cycle 55 or 56 finds the Y of a sprite in wait equal to the raster line.
func (c *Chip) nextDMACheck(wait uint8, absLine uint64, col int) uint64 {
	t := c.t
	l, cc := absLine, colSprite55
	switch {
	case col == colSprite55:
		cc = colSprite56
	case col > colSprite55:
		l++
	}
	r0 := int(l % uint64(t.lines))
	d := t.lines
	for ; wait != 0; wait &= wait - 1 {
		k := bits.TrailingZeros8(wait)
		for r := int(c.regs[2*k+1]); r < t.lines; r += 256 {
			dd := r - r0
			if dd < 0 {
				dd += t.lines
			}
			d = min(d, dd)
		}
	}
	if d == 0 {
		return l*uint64(t.cpl) + uint64(cc)
	}
	return (l+uint64(d))*uint64(t.cpl) + colSprite55
}
