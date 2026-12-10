package vic

import (
	"math"
	"math/rand"
	"slices"
	"testing"
)

var models = []struct {
	name  string
	model Model
	cpl   int
	lines int
	frame int
	// 1-based cycle of the p-access of sprite 0 (Bauer 3.6.3 diagrams).
	p0 int
}{
	{"6569", PAL6569, 63, 312, 19656, 58},
	{"6567R8", NTSC6567R8, 65, 263, 17095, 60},
	{"6567R56A", NTSC6567R56A, 64, 262, 16768, 59},
}

// at returns the absolute cycle of a 1-based cycle in a raster line of
// the first frame.
func at(cpl, line, cycle int) uint64 { return uint64(line*cpl + cycle - 1) }

// baCycles returns the 1-based cycles of a line in which BA is low. The
// chip must not be past the line.
func baCycles(c *Chip, line int) []int {
	var out []int
	cpl := c.model.CyclesPerLine()
	for cyc := 1; cyc <= cpl; cyc++ {
		if c.BA(at(cpl, line, cyc)) {
			out = append(out, cyc)
		}
	}
	return out
}

func uniq(s []int) []int {
	slices.Sort(s)
	return slices.Compact(s)
}

func span(from, to int) []int {
	var out []int
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

// firstIRQ scans cycles from..to for the first with IRQ() true.
func firstIRQ(c *Chip, from, to uint64) (uint64, bool) {
	for t := from; t <= to; t++ {
		c.Advance(t)
		if c.IRQ() {
			return t, true
		}
	}
	return 0, false
}

func TestFrameLength(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			if got := m.model.FrameCycles(); got != m.frame {
				t.Fatalf("FrameCycles = %d, want %d", got, m.frame)
			}
			if m.model.CyclesPerLine() != m.cpl || m.model.Lines() != m.lines {
				t.Fatalf("geometry %d x %d", m.model.CyclesPerLine(), m.model.Lines())
			}
			c := New(m.model)
			f := uint64(m.frame)
			// Line 0 starts with the old raster value for one cycle.
			if got := c.Read(regRaster, f-1); int(got) != (m.lines-1)&0xff {
				t.Errorf("last cycle raster low = %d", got)
			}
			if got := c.Read(regCtrl1, f-1) >> 7; int(got) != (m.lines-1)>>8 {
				t.Errorf("last cycle raster bit 8 = %d", got)
			}
			if got := c.Read(regRaster, f+1); got != 0 {
				t.Errorf("raster in cycle 2 of line 0 = %d, want 0", got)
			}
			if got := c.Read(regRaster, 2*f+uint64(m.cpl)); got != 1 {
				t.Errorf("raster at line 1 of frame 2 = %d, want 1", got)
			}
		})
	}
}

func TestRasterIRQCycle(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			// Normal line: first cycle of the line (Bauer 3.12).
			c := New(m.model)
			c.Write(regRaster, 100, 0)
			c.Write(regMask, 1, 0)
			got, ok := firstIRQ(c, 1, uint64(m.frame))
			if want := at(m.cpl, 100, 1); !ok || got != want {
				t.Errorf("line 100 IRQ at %d, want %d", got, want)
			}

			// Line 0: one cycle later, in cycle 2 (Bauer 3.6.3).
			c = New(m.model)
			c.Write(regMask, 1, 0)
			c.Write(regRaster, 0, 0)
			got, ok = firstIRQ(c, 0, uint64(m.frame))
			if !ok || got != 1 {
				t.Errorf("line 0 IRQ at %d, want 1", got)
			}
			// And again one frame later, not in between.
			c.Write(regIRQ, 1, 5)
			got, ok = firstIRQ(c, 6, 3*uint64(m.frame))
			if want := uint64(m.frame) + 1; !ok || got != want {
				t.Errorf("second line 0 IRQ at %d, want %d", got, want)
			}

			// Bit 8 of the compare value.
			c = New(m.model)
			c.Write(regMask, 1, 0)
			c.Write(regCtrl1, 0x80, 0)
			c.Write(regRaster, byte(256&0xff), 0)
			got, ok = firstIRQ(c, 1, uint64(m.frame))
			if want := at(m.cpl, 256, 1); !ok || got != want {
				t.Errorf("line 256 IRQ at %d, want %d", got, want)
			}

			// A compare past the last line never fires.
			c = New(m.model)
			c.Write(regMask, 1, 0)
			c.Write(regCtrl1, 0x80, 0)
			c.Write(regRaster, 0xff, 0)
			if got, ok = firstIRQ(c, 1, 2*uint64(m.frame)); ok {
				t.Errorf("IRQ for line 511 at %d", got)
			}
		})
	}
}

func TestImmediateTrigger(t *testing.T) {
	c := New(PAL6569)
	c.Write(regRaster, 200, 0)
	c.Write(regMask, 1, 0)
	w := at(63, 50, 20)
	c.Write(regRaster, 49, w)
	if c.IRQ() {
		t.Fatal("IRQ for a compare on another line")
	}
	c.Write(regRaster, 50, w+1)
	if !c.IRQ() {
		t.Fatal("no IRQ after writing the current line")
	}
	c.Write(regIRQ, 1, w+2)
	c.Write(regRaster, 50, w+3) // no new edge
	if c.IRQ() {
		t.Fatal("IRQ again for an unchanged compare")
	}
	// Also through bit 8 of $11: line 256 + 0, compare low byte 0 first.
	c = New(PAL6569)
	c.Write(regRaster, 5, 0)
	c.Write(regMask, 1, 0)
	w = at(63, 256, 5)
	c.Write(regIRQ, 1, w)
	c.Write(regCtrl1, 0, w)
	c.Write(regRaster, 0, w)
	if c.IRQ() {
		t.Fatal("IRQ at compare 0 on line 256")
	}
	c.Write(regCtrl1, 0x80, w+1)
	if !c.IRQ() {
		t.Fatal("no IRQ after setting bit 8 for the current line")
	}
}

func TestIRQAcknowledge(t *testing.T) {
	c := New(PAL6569)
	c.Write(regRaster, 10, 0)
	if got := c.Read(regIRQ, at(63, 11, 1)); got != 0x71 {
		t.Errorf("masked latch reads %#x, want $71", got)
	}
	if c.IRQ() {
		t.Error("IRQ with the mask clear")
	}
	c.Write(regMask, 1, at(63, 11, 2))
	if !c.IRQ() {
		t.Fatal("unmasking a latched bit did not raise IRQ")
	}
	if got := c.Read(regIRQ, at(63, 11, 3)); got != 0xf1 {
		t.Errorf("$19 = %#x, want $f1", got)
	}
	c.Write(regIRQ, 0x02, at(63, 11, 4)) // other bits leave bit 0 alone
	if !c.IRQ() {
		t.Error("writing 0 to bit 0 cleared it")
	}
	c.Write(regIRQ, 0x01, at(63, 11, 5))
	if c.IRQ() || c.Read(regIRQ, at(63, 11, 6)) != 0x70 {
		t.Error("write of 1 did not acknowledge")
	}
	if got := c.Read(regMask, at(63, 11, 7)); got != 0xf1 {
		t.Errorf("$1A = %#x, want $f1", got)
	}
}

func TestRegisterReadback(t *testing.T) {
	c := New(PAL6569)
	cases := []struct {
		reg, w, want byte
	}{
		{0x00, 0x12, 0x12},
		{0x16, 0x08, 0xc8},
		{0x18, 0x14, 0x15},
		{0x20, 0x03, 0xf3},
		{0x2e, 0x0f, 0xff},
		{0x2f, 0x55, 0xff},
		{0x3f, 0x55, 0xff},
		{0x1e, 0x55, 0x00},
	}
	for _, tc := range cases {
		c.Write(tc.reg, tc.w, 10)
		if got := c.Read(tc.reg, 11); got != tc.want {
			t.Errorf("reg $%02x: wrote %#x, read %#x, want %#x", tc.reg, tc.w, got, tc.want)
		}
	}
	// Registers mirror every 64 bytes on the glue side; reg is masked.
	c.Write(0x40, 0x77, 12)
	if c.Read(0x00, 13) != 0x77 {
		t.Error("reg is not masked to 6 bits")
	}
}

// Bauer 3.5 and 3.7.2: BA low in cycles 12-54, c-accesses in 15-54.
func TestBadLineBA(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			c := New(m.model)
			c.Write(regCtrl1, 0x10|3, 0) // DEN, YSCROLL 3
			for _, tc := range []struct {
				line int
				want []int
			}{
				{0x2b, nil},          // before line $30
				{0x30, nil},          // 0x30&7 == 0
				{0x32, nil},          // 2
				{0x33, span(12, 54)}, // first bad line, 3
				{0x34, nil},          // 4
				{0x3b, span(12, 54)}, // 3 again
				{0xf3, span(12, 54)}, // last bad line, 0xf3&7 == 3
				{0xfb, nil},          // beyond $f7
			} {
				got := baCycles(c, tc.line)
				if !slices.Equal(got, tc.want) {
					t.Errorf("line $%02x: BA low in %v, want %v", tc.line, got, tc.want)
				}
			}
			// 43 low cycles, the first 3 let writes pass, 40 are stolen.
			if n := len(span(12, 54)) - 3; n != 40 {
				t.Fatalf("stolen = %d", n)
			}
		})
	}
}

func TestBadLinesPerFrame(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			count := func(ctrl byte) int {
				c := New(m.model)
				c.Write(regCtrl1, ctrl, 0)
				n := 0
				for cyc := uint64(0); cyc < uint64(m.frame); cyc++ {
					if c.BA(cyc) {
						n++
					}
				}
				return n
			}
			if got := count(0x10); got != 25*43 {
				t.Errorf("YSCROLL 0: %d low cycles, want %d", got, 25*43)
			}
			// DEN off: no bad lines (Bauer 3.5).
			if got := count(0x03); got != 0 {
				t.Errorf("DEN off: %d low cycles", got)
			}
		})
	}
}

// DEN must be on in some cycle of line $30.
func TestDENLatch(t *testing.T) {
	c := New(PAL6569)
	c.Write(regCtrl1, 0x10, 0)
	c.Write(regCtrl1, 0x00, at(63, 0x2f, 30)) // off before line $30
	if got := baCycles(c, 0x38); got != nil {
		t.Errorf("DEN off in line $30: BA %v", got)
	}
	// On late in line $30: latched for the rest of the frame.
	c = New(PAL6569)
	c.Write(regCtrl1, 0x00, 0)
	c.Write(regCtrl1, 0x10, at(63, 0x30, 60))
	if got := baCycles(c, 0x40); !slices.Equal(got, span(12, 54)) {
		t.Errorf("DEN set in line $30: BA %v", got)
	}
	// Set after line $30: no bad lines this frame, but next frame yes.
	c = New(PAL6569)
	c.Write(regCtrl1, 0x10, at(63, 0x31, 1))
	if got := baCycles(c, 0x40); got != nil {
		t.Errorf("DEN set after line $30: BA %v", got)
	}
	if got := c.Read(regCtrl1, at(63, 0x40, 63)); got&0x10 == 0 {
		t.Fatal("DEN bit lost")
	}
	f := uint64(19656)
	for cyc := at(63, 0x41, 1); cyc < f+at(63, 0x40, 1); cyc += 63 {
		c.Advance(cyc)
	}
	if got := baCycles2(c, f, 0x40); !slices.Equal(got, span(12, 54)) {
		t.Errorf("DEN on from before line $30 of frame 2: BA %v", got)
	}
}

// baCycles2 is baCycles for a line in a later frame starting at base.
func baCycles2(c *Chip, base uint64, line int) []int {
	var out []int
	for cyc := 1; cyc <= 63; cyc++ {
		if c.BA(base + at(63, line, cyc)) {
			out = append(out, cyc)
		}
	}
	return out
}

// Bauer 3.5 and 3.7.2 rule 3: the condition is tested every cycle, so a
// YSCROLL change creates or cancels a bad line, and BA follows from the
// cycle after the write.
func TestYScrollChange(t *testing.T) {
	c := New(PAL6569)
	c.Write(regCtrl1, 0x10, 0)
	// Line $40 has YSCROLL 0: bad. Move YSCROLL to 1 in line $3f.
	c.Write(regCtrl1, 0x10|1, at(63, 0x3f, 10))
	if got := baCycles(c, 0x40); got != nil {
		t.Errorf("line $40 after YSCROLL 1: BA %v", got)
	}
	if got := baCycles(c, 0x41); !slices.Equal(got, span(12, 54)) {
		t.Errorf("line $41 after YSCROLL 1: BA %v", got)
	}

	// Created mid-line: YSCROLL becomes 3 in cycle 20 of line $43.
	c.Write(regCtrl1, 0x10|3, at(63, 0x43, 20))
	got := baCycles(c, 0x43)
	if !slices.Equal(got, span(21, 54)) {
		t.Errorf("created in cycle 20: BA %v, want 21-54", got)
	}

	// Cancelled mid-line: YSCROLL leaves 3 in cycle 20 of line $4b. The
	// cycles up to 20 see the old value.
	c.Advance(at(63, 0x4b, 1) - 1)
	got = nil
	for cyc := 1; cyc <= 63; cyc++ {
		if cyc == 20 {
			c.Write(regCtrl1, 0x10|4, at(63, 0x4b, 20))
		}
		if c.BA(at(63, 0x4b, cyc)) {
			got = append(got, cyc)
		}
	}
	if !slices.Equal(got, span(12, 20)) {
		t.Errorf("cancelled in cycle 20: BA %v, want 12-20", got)
	}
}

// Sprite DMA: BA low 3 cycles before the first s-access (Bauer 3.8.1 and
// the diagrams of 3.6.3). Sprite 0 has its p-access in cycle p0, its
// s-accesses in cycles p0 and p0+1.
func TestSpriteDMA(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			c := New(m.model)
			c.Write(1, 100, 0)          // sprite 0 Y
			c.Write(regEnable, 0x01, 0) // sprite 0 on
			if got := baCycles(c, 99); got != nil {
				t.Errorf("line 99: BA %v", got)
			}
			// DMA starts in cycle 55 of the line whose number equals Y.
			want := span(m.p0-3, m.p0+1)
			if got := baCycles(c, 100); !slices.Equal(got, want) {
				t.Errorf("line 100: BA %v, want %v", got, want)
			}
			// 21 lines of DMA: lines 100-120, off from cycle 16 of 121.
			if got := baCycles(c, 120); !slices.Equal(got, want) {
				t.Errorf("line 120: BA %v, want %v", got, want)
			}
			if got := baCycles(c, 121); got != nil {
				t.Errorf("line 121: BA %v", got)
			}
		})
	}
}

func TestSpriteDMASeveral(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			c := New(m.model)
			// Sprites 0, 1 and 3: Y 100, 100, 100. Sprites 0-2 sit in the
			// end of the line, sprites 3-7 at the start of the next.
			for _, k := range []int{0, 1, 3} {
				c.Write(byte(2*k+1), 100, 0)
			}
			c.Write(regEnable, 0x0b, 0)
			p0 := m.p0
			// Sprites 0 and 1 merge: cycles p0-3 .. p0+3, then the tail of
			// the window of sprite 3 at the end of the line.
			want := span(p0-3, p0+3)
			tail := span(m.cpl-2, m.cpl) // 3 cycles before cycle 1
			want = uniq(append(want, tail...))
			if got := baCycles(c, 100); !slices.Equal(got, want) {
				t.Errorf("line 100: BA %v, want %v", got, want)
			}
			// Next line: sprite 3 p-access in cycle 1, s in 1-2, BA to 2;
			// sprites 0 and 1 again at the end.
			want = uniq(slices.Concat(span(1, 2), span(p0-3, p0+3), tail))
			if got := baCycles(c, 101); !slices.Equal(got, want) {
				t.Errorf("line 101: BA %v, want %v", got, want)
			}
			// Sprite 3 data comes one line after sprite 0-2: line 121
			// starts with it, but has no sprite 0-2 window.
			if got := baCycles(c, 121); !slices.Equal(got, span(1, 2)) {
				t.Errorf("line 121: BA %v, want 1-2", got)
			}
			if got := baCycles(c, 122); got != nil {
				t.Errorf("line 122: BA %v", got)
			}
		})
	}
}

// Y expansion: each data row is fetched in two lines (Bauer 3.8.1 rules 2,
// 3, 7 and 8), so DMA lasts 42 lines.
func TestSpriteDMAExpanded(t *testing.T) {
	c := New(PAL6569)
	c.Write(1, 100, 0)
	c.Write(regYExp, 1, 0)
	c.Write(regEnable, 1, 0)
	n := 0
	for line := 99; line < 150; line++ {
		if len(baCycles(c, line)) > 0 {
			n++
		}
	}
	if n != 42 {
		t.Errorf("expanded sprite DMA on %d lines, want 42", n)
	}
	c = New(PAL6569)
	c.Write(1, 100, 0)
	c.Write(regEnable, 1, 0)
	n = 0
	for line := 99; line < 150; line++ {
		if len(baCycles(c, line)) > 0 {
			n++
		}
	}
	if n != 21 {
		t.Errorf("sprite DMA on %d lines, want 21", n)
	}
}

// The cycle 56 check still starts DMA, but BA then lags.
func TestSpriteDMALateEnable(t *testing.T) {
	c := New(PAL6569)
	c.Write(1, 100, 0)
	c.Write(regEnable, 1, at(63, 100, 55)) // after the cycle 55 check
	got := baCycles(c, 100)
	if !slices.Equal(got, span(56, 59)) {
		t.Errorf("late enable: BA %v, want 56-59", got)
	}
	c = New(PAL6569)
	c.Write(1, 100, 0)
	c.Write(regEnable, 1, at(63, 100, 56)) // after both checks
	if got := baCycles(c, 100); got != nil {
		t.Errorf("enable after cycle 56: BA %v", got)
	}
}

type state struct{ ba, irq bool }

func (c *Chip) state(t uint64) state {
	b := c.BA(t)
	return state{b, c.IRQ()}
}

// randomOp applies a random register write.
func randomOp(rng *rand.Rand, m Model, c *Chip, cycle uint64) {
	switch rng.Intn(9) {
	case 0:
		c.Write(regCtrl1, byte(rng.Intn(256))&^0x80|byte(rng.Intn(2))<<7, cycle)
		if rng.Intn(2) == 0 {
			c.Write(regCtrl1, 0x10|byte(rng.Intn(8)), cycle)
		}
	case 1:
		c.Write(regRaster, byte(rng.Intn(256)), cycle)
	case 2:
		c.Write(regEnable, byte(rng.Intn(256)), cycle)
	case 3:
		c.Write(regYExp, byte(rng.Intn(256)), cycle)
	case 4, 5:
		c.Write(byte(2*rng.Intn(8)+1), byte(30+rng.Intn(40)), cycle)
	case 6:
		c.Write(regIRQ, byte(rng.Intn(256)), cycle)
	case 7:
		c.Write(regMask, byte(rng.Intn(256)), cycle)
	case 8:
		c.Write(regCtrl1, 0x10|byte(rng.Intn(8)), cycle)
	}
}

// Property: no IRQ or BA change before NextEvent, and jumping gives the
// same BA and IRQ as stepping one cycle at a time.
func TestNextEventProperty(t *testing.T) {
	for _, m := range models {
		t.Run(m.name, func(t *testing.T) {
			rng := rand.New(rand.NewSource(int64(m.model) + 7))
			lazy := New(m.model)
			step := New(m.model)
			var cycle uint64
			for i := 0; i < 400; i++ {
				// A write at some random gap, to both chips.
				gap := uint64(rng.Intn(3*m.cpl) + 1)
				if rng.Intn(10) == 0 {
					gap = uint64(rng.Intn(2 * m.frame))
				}
				for k := uint64(1); k < gap; k++ {
					step.state(cycle + k)
				}
				cycle += gap
				seed := rng.Int63()
				randomOp(rand.New(rand.NewSource(seed)), m.model, lazy, cycle)
				step.Advance(cycle)
				randomOp(rand.New(rand.NewSource(seed)), m.model, step, cycle)
				if a, b := lazy.state(cycle), step.state(cycle); a != b {
					t.Fatalf("cycle %d: lazy %v, stepped %v", cycle, a, b)
				}

				next := lazy.NextEvent(cycle)
				if next <= cycle {
					t.Fatalf("NextEvent(%d) = %d", cycle, next)
				}
				base := lazy.state(cycle)
				limit := cycle + 2*uint64(m.frame)
				if next < limit {
					limit = next
				}
				for k := cycle + 1; k < limit; k++ {
					if got := step.state(k); got != base {
						t.Fatalf("cycle %d: state changed to %v from %v before NextEvent %d (asked at %d)", k, got, base, next, cycle)
					}
				}
				cycle = limit - 1
				if next == math.MaxUint64 {
					cycle = cycle + 1
				}
				if got := lazy.state(cycle); got != step.state(cycle) {
					t.Fatalf("cycle %d: lazy %v, stepped %v", cycle, got, step.state(cycle))
				}
			}
		})
	}
}

// A write of a register that Scheduled does not report leaves BA, IRQ and
// NextEvent alone.
func TestScheduled(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for _, m := range models {
		c := New(m.model)
		var cycle uint64
		for range 3000 {
			cycle += uint64(rng.Intn(2 * m.cpl))
			randomOp(rng, m.model, c, cycle)
			cycle++
			reg := byte(rng.Intn(64))
			if Scheduled(reg) {
				continue
			}
			before, next := c.state(cycle), c.NextEvent(cycle)
			c.Write(reg, byte(rng.Intn(256)), cycle)
			if after := c.state(cycle); after != before || c.NextEvent(cycle) != next {
				t.Fatalf("%s: write of $%02X changed the schedule", m.name, reg)
			}
		}
	}
}
