package mos6510

// read does one read cycle. Pages not in IO read RAM directly. While RDY is
// low the cycle is repeated, advancing Cycles, until RDY goes high; the held
// cycles do not reach the Bus.
func (c *CPU) read(addr uint16) byte {
	if c.Cycles < c.NextEvent && !c.rdy && addr > 1 && !c.IO[addr>>8] {
		c.Cycles++
		return c.RAM[addr]
	}
	return c.readSlow(addr)
}

// readSlow handles events, RDY, the port and IO pages.
func (c *CPU) readSlow(addr uint16) byte {
	if c.Cycles >= c.NextEvent {
		c.bus.Event(c)
	}
	if c.rdy {
		c.stall()
	}
	var v byte
	switch {
	case addr < 2 && c.Model.Port:
		v = c.portRead(addr)
	case c.IO[addr>>8]:
		v = c.bus.Read(addr)
	default:
		v = c.RAM[addr]
	}
	c.Cycles++
	return v
}

// stall burns cycles while RDY is low.
func (c *CPU) stall() {
	last := c.pollAt == c.Cycles
	for c.rdy {
		c.stalled = true
		c.Cycles++
		if c.Cycles >= c.NextEvent {
			c.bus.Event(c)
		}
	}
	if last {
		c.poll()
	}
}

// write does one write cycle. Writes complete even while RDY is low.
func (c *CPU) write(addr uint16, v byte) {
	if c.Cycles >= c.NextEvent {
		c.bus.Event(c)
	}
	switch {
	case addr < 2 && c.Model.Port:
		c.portWrite(addr, v)
	case c.IO[addr>>8]:
		c.bus.Write(addr, v)
	default:
		c.RAM[addr] = v
	}
	c.Cycles++
}

func (c *CPU) fetch() byte {
	v := c.read(c.PC)
	c.PC++
	return v
}

func (c *CPU) push(v byte) {
	c.write(0x100|uint16(c.S), v)
	c.S--
}

func (c *CPU) pull() byte {
	c.S++
	return c.read(0x100 | uint16(c.S))
}

// Addressing modes. Each runs the cycles up to the last access and returns
// the effective address. The w variants of the indexed modes always do the
// dummy read of the uncorrected address, as stores and RMW do; reads do it
// only when the index crosses a page.

func (c *CPU) aImm() uint16 {
	a := c.PC
	c.PC++
	return a
}

func (c *CPU) aZP() uint16 { return uint16(c.fetch()) }

func (c *CPU) aZPX() uint16 {
	a := c.fetch()
	c.read(uint16(a))
	return uint16(a + c.X)
}

func (c *CPU) aZPY() uint16 {
	a := c.fetch()
	c.read(uint16(a))
	return uint16(a + c.Y)
}

func (c *CPU) aAbs() uint16 {
	lo := c.fetch()
	return uint16(c.fetch())<<8 | uint16(lo)
}

func (c *CPU) index(base uint16, idx byte, w bool) uint16 {
	l := base&0xff + uint16(idx)
	a := base&0xff00 | l&0xff
	if l > 0xff {
		c.read(a)
		return a + 0x100
	}
	if w {
		c.read(a)
	}
	return a
}

func (c *CPU) aAbsX(w bool) uint16 { return c.index(c.aAbs(), c.X, w) }
func (c *CPU) aAbsY(w bool) uint16 { return c.index(c.aAbs(), c.Y, w) }

func (c *CPU) aIndX() uint16 {
	p := c.fetch()
	c.read(uint16(p))
	p += c.X
	lo := c.read(uint16(p))
	return uint16(c.read(uint16(p+1)))<<8 | uint16(lo)
}

// aPtr reads the zero-page pointer of (zp),Y and returns its base address.
func (c *CPU) aPtr() uint16 {
	p := c.fetch()
	lo := c.read(uint16(p))
	return uint16(c.read(uint16(p+1)))<<8 | uint16(lo)
}

func (c *CPU) aIndY(w bool) uint16 { return c.index(c.aPtr(), c.Y, w) }

// rd runs the last cycle of a read instruction: poll, read, apply.
func (c *CPU) rd(k int, addr uint16) {
	c.poll()
	c.readOp(k, c.read(addr))
}

// wr runs the last cycle of a store.
func (c *CPU) wr(v byte, addr uint16) {
	c.poll()
	c.write(addr, v)
}

// rmw runs a read-modify-write: the old value is written back before the
// new one.
func (c *CPU) rmw(k int, addr uint16) {
	v := c.read(addr)
	c.write(addr, v)
	v = c.rmwOp(k, v)
	c.poll()
	c.write(addr, v)
}

// imp is the last cycle of an implied or accumulator instruction: a dummy
// read of the next byte.
func (c *CPU) imp() {
	c.poll()
	c.read(c.PC)
}

// branch runs a relative branch. Every branch polls before its second
// cycle, as a two-cycle instruction does. A taken branch on the same page
// does not poll again, so an interrupt arriving in its third cycle waits
// one more instruction (Visual6502 wiki, "6502 Timing of Interrupt
// Handling").
func (c *CPU) branch(taken bool) {
	c.poll()
	if !taken {
		c.read(c.PC)
		c.PC++
		return
	}
	off := c.fetch()
	c.read(c.PC)
	t := c.PC + uint16(int8(off))
	if t&0xff00 == c.PC&0xff00 {
		c.PC = t
		return
	}
	c.poll()
	c.read(c.PC&0xff00 | t&0xff)
	c.PC = t
}

// unstable runs SHA, SHX, SHY and TAS on base+idx. The stored value is val
// & (H+1) where H is the base high byte, unless RDY held the dummy read
// before the write. When the index crosses a page, the target high byte is
// replaced by the stored value.
func (c *CPU) unstable(base uint16, idx byte, val byte) {
	l := base&0xff + uint16(idx)
	a := base&0xff00 | l&0xff
	c.stalled = false
	c.read(a)
	if !c.stalled {
		val &= byte(base>>8) + 1
	}
	if l > 0xff {
		a = uint16(val)<<8 | a&0xff
	}
	c.poll()
	c.write(a, val)
}

// jam runs the 11 read cycles a JAM opcode takes before the CPU locks up
// (from the SingleStepTests traces): the operand byte, then the vector
// bytes, then $FFFF repeatedly. PC stays after the opcode.
func (c *CPU) jam() {
	c.read(c.PC)
	c.read(0xffff)
	c.read(0xfffe)
	c.read(0xfffe)
	for range 6 {
		c.read(0xffff)
	}
	c.Jammed = true
}

// Read instructions with the operation inlined; they skip the kind switch of readOp.

func (c *CPU) rdORA(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.A |= v
	c.nz(c.A)
}

func (c *CPU) rdAND(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.A &= v
	c.nz(c.A)
}

func (c *CPU) rdEOR(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.A ^= v
	c.nz(c.A)
}

func (c *CPU) rdADC(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.adc(v)
}

func (c *CPU) rdSBC(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.sbc(v)
}

func (c *CPU) rdCMP(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.cmp(c.A, v)
}

func (c *CPU) rdLDA(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.A = v
	c.nz(v)
}

func (c *CPU) rdLDX(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.X = v
	c.nz(v)
}

func (c *CPU) rdLDY(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.Y = v
	c.nz(v)
}

func (c *CPU) rdCPX(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.cmp(c.X, v)
}

func (c *CPU) rdCPY(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.cmp(c.Y, v)
}

func (c *CPU) rdBIT(addr uint16) {
	c.poll()
	v := c.read(addr)
	p := c.P&^(FlagN|FlagV|FlagZ) | v&(FlagN|FlagV)
	if c.A&v == 0 {
		p |= FlagZ
	}
	c.P = p
}

func (c *CPU) rdLAX(addr uint16) {
	c.poll()
	v := c.read(addr)
	c.A, c.X = v, v
	c.nz(v)
}
