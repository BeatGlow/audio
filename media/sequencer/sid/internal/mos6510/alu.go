package mos6510

// Operation kinds for read and read-modify-write instructions.
const (
	kORA = iota
	kAND
	kEOR
	kADC
	kSBC
	kCMP
	kLDA
	kLDX
	kLDY
	kCPX
	kCPY
	kBIT
	kLAX
	kLAS
	kANC
	kALR
	kARR
	kSBX
	kANE
	kLXA
	kNOP
	kASL
	kLSR
	kROL
	kROR
	kINC
	kDEC
	kSLO
	kRLA
	kSRE
	kRRA
	kDCP
	kISC
)

func (c *CPU) nz(v byte) {
	p := c.P&^(FlagN|FlagZ) | v&FlagN
	if v == 0 {
		p |= FlagZ
	}
	c.P = p
}

func (c *CPU) setC(on bool) {
	c.P &^= FlagC
	if on {
		c.P |= FlagC
	}
}

func (c *CPU) readOp(k int, v byte) {
	switch k {
	case kORA:
		c.A |= v
		c.nz(c.A)
	case kAND:
		c.A &= v
		c.nz(c.A)
	case kEOR:
		c.A ^= v
		c.nz(c.A)
	case kADC:
		c.adc(v)
	case kSBC:
		c.sbc(v)
	case kCMP:
		c.cmp(c.A, v)
	case kLDA:
		c.A = v
		c.nz(v)
	case kLDX:
		c.X = v
		c.nz(v)
	case kLDY:
		c.Y = v
		c.nz(v)
	case kCPX:
		c.cmp(c.X, v)
	case kCPY:
		c.cmp(c.Y, v)
	case kBIT:
		p := c.P&^(FlagN|FlagV|FlagZ) | v&(FlagN|FlagV)
		if c.A&v == 0 {
			p |= FlagZ
		}
		c.P = p
	case kLAX:
		c.A, c.X = v, v
		c.nz(v)
	case kLAS:
		v &= c.S
		c.A, c.X, c.S = v, v, v
		c.nz(v)
	case kANC:
		c.A &= v
		c.nz(c.A)
		c.setC(c.A&0x80 != 0)
	case kALR:
		c.A = c.lsr(c.A & v)
	case kARR:
		c.arr(v)
	case kSBX:
		t := c.A & c.X
		c.setC(t >= v)
		c.X = t - v
		c.nz(c.X)
	case kANE:
		c.A = (c.A | c.Model.ANEMagic) & c.X & v
		c.nz(c.A)
	case kLXA:
		c.A = (c.A | c.Model.LXAMagic) & v
		c.X = c.A
		c.nz(c.A)
	}
}

func (c *CPU) rmwOp(k int, v byte) byte {
	switch k {
	case kASL:
		return c.asl(v)
	case kLSR:
		return c.lsr(v)
	case kROL:
		return c.rol(v)
	case kROR:
		return c.ror(v)
	case kINC:
		v++
		c.nz(v)
	case kDEC:
		v--
		c.nz(v)
	case kSLO:
		v = c.asl(v)
		c.A |= v
		c.nz(c.A)
	case kRLA:
		v = c.rol(v)
		c.A &= v
		c.nz(c.A)
	case kSRE:
		v = c.lsr(v)
		c.A ^= v
		c.nz(c.A)
	case kRRA:
		v = c.ror(v)
		c.adc(v)
	case kDCP:
		v--
		c.cmp(c.A, v)
	case kISC:
		v++
		c.sbc(v)
	}
	return v
}

func (c *CPU) asl(v byte) byte {
	c.setC(v&0x80 != 0)
	v <<= 1
	c.nz(v)
	return v
}

func (c *CPU) lsr(v byte) byte {
	c.setC(v&1 != 0)
	v >>= 1
	c.nz(v)
	return v
}

func (c *CPU) rol(v byte) byte {
	cin := c.P & FlagC
	c.setC(v&0x80 != 0)
	v = v<<1 | cin
	c.nz(v)
	return v
}

func (c *CPU) ror(v byte) byte {
	cin := c.P & FlagC << 7
	c.setC(v&1 != 0)
	v = v>>1 | cin
	c.nz(v)
	return v
}

func (c *CPU) cmp(r, v byte) {
	c.setC(r >= v)
	c.nz(r - v)
}

// adc adds with carry. In decimal mode it follows the NMOS description in
// Bruce Clark, "Decimal Mode" (6502.org): A and C come from the BCD-corrected
// sum, Z from the binary sum, N and V from the intermediate signed sum of
// the high nibbles after the low digit was corrected.
func (c *CPU) adc(v byte) {
	a := c.A
	cin := int(c.P & FlagC)
	sum := int(a) + int(v) + cin
	if c.P&FlagD == 0 {
		r := byte(sum)
		p := c.P&^(FlagC|FlagV) | byte(sum>>8)
		if (a^r)&(v^r)&0x80 != 0 {
			p |= FlagV
		}
		c.P = p
		c.A = r
		c.nz(r)
		return
	}
	al := int(a&0xf) + int(v&0xf) + cin
	if al >= 0xa {
		al = (al+6)&0xf + 0x10
	}
	s := int(int8(a&0xf0)) + int(int8(v&0xf0)) + al
	h := int(a&0xf0) + int(v&0xf0) + al
	if h >= 0xa0 {
		h += 0x60
	}
	p := c.P &^ (FlagN | FlagV | FlagZ | FlagC)
	if byte(sum) == 0 {
		p |= FlagZ
	}
	if s&0x80 != 0 {
		p |= FlagN
	}
	if s < -128 || s > 127 {
		p |= FlagV
	}
	if h >= 0x100 {
		p |= FlagC
	}
	c.P = p
	c.A = byte(h)
}

// sbc subtracts with borrow. On NMOS all flags are those of the binary
// subtraction; decimal mode only changes A (Clark, "Decimal Mode").
func (c *CPU) sbc(v byte) {
	a := c.A
	cin := int(c.P & FlagC)
	d := c.P & FlagD
	c.P &^= FlagD
	c.adc(^v)
	c.P |= d
	if d == 0 {
		return
	}
	al := int(a&0xf) - int(v&0xf) + cin - 1
	if al < 0 {
		al = (al-6)&0xf - 0x10
	}
	r := int(a&0xf0) - int(v&0xf0) + al
	if r < 0 {
		r -= 0x60
	}
	c.A = byte(r)
}

// arr is AND then ROR with the odd flag results of the NMOS chip. The
// decimal-mode fixups follow the description in "No More Secrets" (Groepaz,
// 2008) and the 64doc undocumented opcode notes.
func (c *CPU) arr(v byte) {
	t := c.A & v
	cin := c.P & FlagC
	r := t>>1 | cin<<7
	if c.P&FlagD == 0 {
		c.A = r
		c.nz(r)
		p := c.P &^ (FlagC | FlagV)
		if r&0x40 != 0 {
			p |= FlagC
		}
		if (r^r<<1)&0x40 != 0 {
			p |= FlagV
		}
		c.P = p
		return
	}
	p := c.P &^ (FlagN | FlagZ | FlagC | FlagV)
	p |= cin << 7
	if r == 0 {
		p |= FlagZ
	}
	if (t^r)&0x40 != 0 {
		p |= FlagV
	}
	if t&0x0f+t&1 > 5 {
		r = r&0xf0 | (r+6)&0x0f
	}
	if int(t&0xf0)+int(t&0x10) > 0x50 {
		r += 0x60
		p |= FlagC
	}
	c.P = p
	c.A = r
}
