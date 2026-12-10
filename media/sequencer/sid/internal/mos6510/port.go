package mos6510

// 6510 port at $00 (direction) and $01 (data), enabled by Model.Port.
//
// Reads of $00 return the direction register. Reads of $01 return, per bit:
//   - output bits (direction 1): the data register bit;
//   - bits 0 to 2 as inputs: 1, the pull-ups;
//   - bit 3, 6 and 7 as inputs: floating. A bit last driven as an output
//     keeps that value for Model.PortDecay cycles after it was switched to
//     input, then reads 0. A bit never driven reads 0;
//   - bit 4 as input: 1, the cassette sense line with no key pressed;
//   - bit 5 as input: 0.
//
// Writes store into the port and also into RAM at $00 and $01, as the C64
// does. OnPort runs after every write with the driven lines.

// floating bits of the port.
const portFloating = 1<<3 | 1<<6 | 1<<7

func (c *CPU) portRead(addr uint16) byte {
	if addr == 0 {
		return c.portDir
	}
	d := c.portDir
	in := ^d
	r := c.portData&d | in&(0x07|0x10)
	for b := uint(3); b < 8; b++ {
		bit := byte(1) << b
		if portFloating&bit != 0 && in&bit != 0 && c.Cycles < c.portFloat[b] {
			r |= c.portBits & bit
		}
	}
	return r
}

func (c *CPU) portWrite(addr uint16, v byte) {
	c.RAM[addr] = v
	if addr == 0 {
		for b := uint(3); b < 8; b++ {
			bit := byte(1) << b
			if portFloating&bit != 0 && c.portDir&bit != 0 && v&bit == 0 {
				c.portBits = c.portBits&^bit | c.portData&bit
				c.portFloat[b] = c.Cycles + c.Model.PortDecay
			}
		}
		c.portDir = v
	} else {
		c.portData = v
	}
	if c.OnPort != nil {
		c.OnPort(c.portData&c.portDir | ^c.portDir)
	}
}
