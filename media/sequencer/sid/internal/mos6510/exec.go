package mos6510

// exec runs the instruction with opcode op after its fetch cycle.
// Every case does the remaining bus cycles in NMOS order and polls the
// interrupt lines before the last one.
func (c *CPU) exec(op byte) {
	switch op {
	case 0x09:
		c.rdORA(c.aImm())
	case 0x05:
		c.rdORA(c.aZP())
	case 0x15:
		c.rdORA(c.aZPX())
	case 0x0d:
		c.rdORA(c.aAbs())
	case 0x1d:
		c.rdORA(c.aAbsX(false))
	case 0x19:
		c.rdORA(c.aAbsY(false))
	case 0x01:
		c.rdORA(c.aIndX())
	case 0x11:
		c.rdORA(c.aIndY(false))
	case 0x29:
		c.rdAND(c.aImm())
	case 0x25:
		c.rdAND(c.aZP())
	case 0x35:
		c.rdAND(c.aZPX())
	case 0x2d:
		c.rdAND(c.aAbs())
	case 0x3d:
		c.rdAND(c.aAbsX(false))
	case 0x39:
		c.rdAND(c.aAbsY(false))
	case 0x21:
		c.rdAND(c.aIndX())
	case 0x31:
		c.rdAND(c.aIndY(false))
	case 0x49:
		c.rdEOR(c.aImm())
	case 0x45:
		c.rdEOR(c.aZP())
	case 0x55:
		c.rdEOR(c.aZPX())
	case 0x4d:
		c.rdEOR(c.aAbs())
	case 0x5d:
		c.rdEOR(c.aAbsX(false))
	case 0x59:
		c.rdEOR(c.aAbsY(false))
	case 0x41:
		c.rdEOR(c.aIndX())
	case 0x51:
		c.rdEOR(c.aIndY(false))
	case 0x69:
		c.rdADC(c.aImm())
	case 0x65:
		c.rdADC(c.aZP())
	case 0x75:
		c.rdADC(c.aZPX())
	case 0x6d:
		c.rdADC(c.aAbs())
	case 0x7d:
		c.rdADC(c.aAbsX(false))
	case 0x79:
		c.rdADC(c.aAbsY(false))
	case 0x61:
		c.rdADC(c.aIndX())
	case 0x71:
		c.rdADC(c.aIndY(false))
	case 0xe9:
		c.rdSBC(c.aImm())
	case 0xe5:
		c.rdSBC(c.aZP())
	case 0xf5:
		c.rdSBC(c.aZPX())
	case 0xed:
		c.rdSBC(c.aAbs())
	case 0xfd:
		c.rdSBC(c.aAbsX(false))
	case 0xf9:
		c.rdSBC(c.aAbsY(false))
	case 0xe1:
		c.rdSBC(c.aIndX())
	case 0xf1:
		c.rdSBC(c.aIndY(false))
	case 0xc9:
		c.rdCMP(c.aImm())
	case 0xc5:
		c.rdCMP(c.aZP())
	case 0xd5:
		c.rdCMP(c.aZPX())
	case 0xcd:
		c.rdCMP(c.aAbs())
	case 0xdd:
		c.rdCMP(c.aAbsX(false))
	case 0xd9:
		c.rdCMP(c.aAbsY(false))
	case 0xc1:
		c.rdCMP(c.aIndX())
	case 0xd1:
		c.rdCMP(c.aIndY(false))
	case 0xa9:
		c.rdLDA(c.aImm())
	case 0xa5:
		c.rdLDA(c.aZP())
	case 0xb5:
		c.rdLDA(c.aZPX())
	case 0xad:
		c.rdLDA(c.aAbs())
	case 0xbd:
		c.rdLDA(c.aAbsX(false))
	case 0xb9:
		c.rdLDA(c.aAbsY(false))
	case 0xa1:
		c.rdLDA(c.aIndX())
	case 0xb1:
		c.rdLDA(c.aIndY(false))
	case 0xa2:
		c.rdLDX(c.aImm())
	case 0xa6:
		c.rdLDX(c.aZP())
	case 0xb6:
		c.rdLDX(c.aZPY())
	case 0xae:
		c.rdLDX(c.aAbs())
	case 0xbe:
		c.rdLDX(c.aAbsY(false))
	case 0xa0:
		c.rdLDY(c.aImm())
	case 0xa4:
		c.rdLDY(c.aZP())
	case 0xb4:
		c.rdLDY(c.aZPX())
	case 0xac:
		c.rdLDY(c.aAbs())
	case 0xbc:
		c.rdLDY(c.aAbsX(false))
	case 0xe0:
		c.rdCPX(c.aImm())
	case 0xe4:
		c.rdCPX(c.aZP())
	case 0xec:
		c.rdCPX(c.aAbs())
	case 0xc0:
		c.rdCPY(c.aImm())
	case 0xc4:
		c.rdCPY(c.aZP())
	case 0xcc:
		c.rdCPY(c.aAbs())
	case 0x24:
		c.rdBIT(c.aZP())
	case 0x2c:
		c.rdBIT(c.aAbs())
	case 0xa7:
		c.rdLAX(c.aZP())
	case 0xb7:
		c.rdLAX(c.aZPY())
	case 0xaf:
		c.rdLAX(c.aAbs())
	case 0xbf:
		c.rdLAX(c.aAbsY(false))
	case 0xa3:
		c.rdLAX(c.aIndX())
	case 0xb3:
		c.rdLAX(c.aIndY(false))
	case 0xbb:
		c.rd(kLAS, c.aAbsY(false))
	case 0xeb:
		c.rdSBC(c.aImm())
	case 0x0b:
		c.rd(kANC, c.aImm())
	case 0x2b:
		c.rd(kANC, c.aImm())
	case 0x4b:
		c.rd(kALR, c.aImm())
	case 0x6b:
		c.rd(kARR, c.aImm())
	case 0xcb:
		c.rd(kSBX, c.aImm())
	case 0x8b:
		c.rd(kANE, c.aImm())
	case 0xab:
		c.rd(kLXA, c.aImm())
	case 0x80:
		c.rd(kNOP, c.aImm())
	case 0x82:
		c.rd(kNOP, c.aImm())
	case 0x89:
		c.rd(kNOP, c.aImm())
	case 0xc2:
		c.rd(kNOP, c.aImm())
	case 0xe2:
		c.rd(kNOP, c.aImm())
	case 0x04:
		c.rd(kNOP, c.aZP())
	case 0x44:
		c.rd(kNOP, c.aZP())
	case 0x64:
		c.rd(kNOP, c.aZP())
	case 0x14:
		c.rd(kNOP, c.aZPX())
	case 0x34:
		c.rd(kNOP, c.aZPX())
	case 0x54:
		c.rd(kNOP, c.aZPX())
	case 0x74:
		c.rd(kNOP, c.aZPX())
	case 0xd4:
		c.rd(kNOP, c.aZPX())
	case 0xf4:
		c.rd(kNOP, c.aZPX())
	case 0x0c:
		c.rd(kNOP, c.aAbs())
	case 0x1c:
		c.rd(kNOP, c.aAbsX(false))
	case 0x3c:
		c.rd(kNOP, c.aAbsX(false))
	case 0x5c:
		c.rd(kNOP, c.aAbsX(false))
	case 0x7c:
		c.rd(kNOP, c.aAbsX(false))
	case 0xdc:
		c.rd(kNOP, c.aAbsX(false))
	case 0xfc:
		c.rd(kNOP, c.aAbsX(false))
	case 0x85:
		c.wr(c.A, c.aZP())
	case 0x95:
		c.wr(c.A, c.aZPX())
	case 0x8d:
		c.wr(c.A, c.aAbs())
	case 0x9d:
		c.wr(c.A, c.aAbsX(true))
	case 0x99:
		c.wr(c.A, c.aAbsY(true))
	case 0x81:
		c.wr(c.A, c.aIndX())
	case 0x91:
		c.wr(c.A, c.aIndY(true))
	case 0x86:
		c.wr(c.X, c.aZP())
	case 0x96:
		c.wr(c.X, c.aZPY())
	case 0x8e:
		c.wr(c.X, c.aAbs())
	case 0x84:
		c.wr(c.Y, c.aZP())
	case 0x94:
		c.wr(c.Y, c.aZPX())
	case 0x8c:
		c.wr(c.Y, c.aAbs())
	case 0x87:
		c.wr(c.A&c.X, c.aZP())
	case 0x97:
		c.wr(c.A&c.X, c.aZPY())
	case 0x8f:
		c.wr(c.A&c.X, c.aAbs())
	case 0x83:
		c.wr(c.A&c.X, c.aIndX())
	case 0x06:
		c.rmw(kASL, c.aZP())
	case 0x16:
		c.rmw(kASL, c.aZPX())
	case 0x0e:
		c.rmw(kASL, c.aAbs())
	case 0x1e:
		c.rmw(kASL, c.aAbsX(true))
	case 0x26:
		c.rmw(kROL, c.aZP())
	case 0x36:
		c.rmw(kROL, c.aZPX())
	case 0x2e:
		c.rmw(kROL, c.aAbs())
	case 0x3e:
		c.rmw(kROL, c.aAbsX(true))
	case 0x46:
		c.rmw(kLSR, c.aZP())
	case 0x56:
		c.rmw(kLSR, c.aZPX())
	case 0x4e:
		c.rmw(kLSR, c.aAbs())
	case 0x5e:
		c.rmw(kLSR, c.aAbsX(true))
	case 0x66:
		c.rmw(kROR, c.aZP())
	case 0x76:
		c.rmw(kROR, c.aZPX())
	case 0x6e:
		c.rmw(kROR, c.aAbs())
	case 0x7e:
		c.rmw(kROR, c.aAbsX(true))
	case 0xc6:
		c.rmw(kDEC, c.aZP())
	case 0xd6:
		c.rmw(kDEC, c.aZPX())
	case 0xce:
		c.rmw(kDEC, c.aAbs())
	case 0xde:
		c.rmw(kDEC, c.aAbsX(true))
	case 0xe6:
		c.rmw(kINC, c.aZP())
	case 0xf6:
		c.rmw(kINC, c.aZPX())
	case 0xee:
		c.rmw(kINC, c.aAbs())
	case 0xfe:
		c.rmw(kINC, c.aAbsX(true))
	case 0x07:
		c.rmw(kSLO, c.aZP())
	case 0x17:
		c.rmw(kSLO, c.aZPX())
	case 0x0f:
		c.rmw(kSLO, c.aAbs())
	case 0x1f:
		c.rmw(kSLO, c.aAbsX(true))
	case 0x1b:
		c.rmw(kSLO, c.aAbsY(true))
	case 0x03:
		c.rmw(kSLO, c.aIndX())
	case 0x13:
		c.rmw(kSLO, c.aIndY(true))
	case 0x27:
		c.rmw(kRLA, c.aZP())
	case 0x37:
		c.rmw(kRLA, c.aZPX())
	case 0x2f:
		c.rmw(kRLA, c.aAbs())
	case 0x3f:
		c.rmw(kRLA, c.aAbsX(true))
	case 0x3b:
		c.rmw(kRLA, c.aAbsY(true))
	case 0x23:
		c.rmw(kRLA, c.aIndX())
	case 0x33:
		c.rmw(kRLA, c.aIndY(true))
	case 0x47:
		c.rmw(kSRE, c.aZP())
	case 0x57:
		c.rmw(kSRE, c.aZPX())
	case 0x4f:
		c.rmw(kSRE, c.aAbs())
	case 0x5f:
		c.rmw(kSRE, c.aAbsX(true))
	case 0x5b:
		c.rmw(kSRE, c.aAbsY(true))
	case 0x43:
		c.rmw(kSRE, c.aIndX())
	case 0x53:
		c.rmw(kSRE, c.aIndY(true))
	case 0x67:
		c.rmw(kRRA, c.aZP())
	case 0x77:
		c.rmw(kRRA, c.aZPX())
	case 0x6f:
		c.rmw(kRRA, c.aAbs())
	case 0x7f:
		c.rmw(kRRA, c.aAbsX(true))
	case 0x7b:
		c.rmw(kRRA, c.aAbsY(true))
	case 0x63:
		c.rmw(kRRA, c.aIndX())
	case 0x73:
		c.rmw(kRRA, c.aIndY(true))
	case 0xc7:
		c.rmw(kDCP, c.aZP())
	case 0xd7:
		c.rmw(kDCP, c.aZPX())
	case 0xcf:
		c.rmw(kDCP, c.aAbs())
	case 0xdf:
		c.rmw(kDCP, c.aAbsX(true))
	case 0xdb:
		c.rmw(kDCP, c.aAbsY(true))
	case 0xc3:
		c.rmw(kDCP, c.aIndX())
	case 0xd3:
		c.rmw(kDCP, c.aIndY(true))
	case 0xe7:
		c.rmw(kISC, c.aZP())
	case 0xf7:
		c.rmw(kISC, c.aZPX())
	case 0xef:
		c.rmw(kISC, c.aAbs())
	case 0xff:
		c.rmw(kISC, c.aAbsX(true))
	case 0xfb:
		c.rmw(kISC, c.aAbsY(true))
	case 0xe3:
		c.rmw(kISC, c.aIndX())
	case 0xf3:
		c.rmw(kISC, c.aIndY(true))
	case 0x0a:
		c.imp()
		c.A = c.asl(c.A)
	case 0x2a:
		c.imp()
		c.A = c.rol(c.A)
	case 0x4a:
		c.imp()
		c.A = c.lsr(c.A)
	case 0x6a:
		c.imp()
		c.A = c.ror(c.A)
	case 0xaa:
		c.imp()
		c.X = c.A
		c.nz(c.X)
	case 0x8a:
		c.imp()
		c.A = c.X
		c.nz(c.A)
	case 0xa8:
		c.imp()
		c.Y = c.A
		c.nz(c.Y)
	case 0x98:
		c.imp()
		c.A = c.Y
		c.nz(c.A)
	case 0xba:
		c.imp()
		c.X = c.S
		c.nz(c.X)
	case 0x9a:
		c.imp()
		c.S = c.X
	case 0xe8:
		c.imp()
		c.X++
		c.nz(c.X)
	case 0xca:
		c.imp()
		c.X--
		c.nz(c.X)
	case 0xc8:
		c.imp()
		c.Y++
		c.nz(c.Y)
	case 0x88:
		c.imp()
		c.Y--
		c.nz(c.Y)
	case 0x18:
		c.imp()
		c.P &^= FlagC
	case 0x38:
		c.imp()
		c.P |= FlagC
	case 0x58:
		c.imp()
		c.P &^= FlagI
	case 0x78:
		c.imp()
		c.P |= FlagI
	case 0xb8:
		c.imp()
		c.P &^= FlagV
	case 0xd8:
		c.imp()
		c.P &^= FlagD
	case 0xf8:
		c.imp()
		c.P |= FlagD
	case 0xea:
		c.imp()
	case 0x1a:
		c.imp()
	case 0x3a:
		c.imp()
	case 0x5a:
		c.imp()
	case 0x7a:
		c.imp()
	case 0xda:
		c.imp()
	case 0xfa:
		c.imp()
	case 0x10:
		c.branch(c.P&FlagN == 0)
	case 0x30:
		c.branch(c.P&FlagN != 0)
	case 0x50:
		c.branch(c.P&FlagV == 0)
	case 0x70:
		c.branch(c.P&FlagV != 0)
	case 0x90:
		c.branch(c.P&FlagC == 0)
	case 0xb0:
		c.branch(c.P&FlagC != 0)
	case 0xd0:
		c.branch(c.P&FlagZ == 0)
	case 0xf0:
		c.branch(c.P&FlagZ != 0)
	case 0x02:
		c.jam()
	case 0x12:
		c.jam()
	case 0x22:
		c.jam()
	case 0x32:
		c.jam()
	case 0x42:
		c.jam()
	case 0x52:
		c.jam()
	case 0x62:
		c.jam()
	case 0x72:
		c.jam()
	case 0x92:
		c.jam()
	case 0xb2:
		c.jam()
	case 0xd2:
		c.jam()
	case 0xf2:
		c.jam()
	case 0x00: // BRK
		c.read(c.PC)
		c.PC++
		c.vector(FlagB)
	case 0x20: // JSR
		lo := c.fetch()
		c.read(0x100 | uint16(c.S))
		c.push(byte(c.PC >> 8))
		c.push(byte(c.PC))
		c.poll()
		c.PC = uint16(c.read(c.PC))<<8 | uint16(lo)
	case 0x40: // RTI
		c.read(c.PC)
		c.read(0x100 | uint16(c.S))
		c.P = c.pull()&^(FlagB|FlagU) | c.P&(FlagB|FlagU)
		lo := c.pull()
		c.poll()
		c.PC = uint16(c.pull())<<8 | uint16(lo)
	case 0x60: // RTS
		c.read(c.PC)
		c.read(0x100 | uint16(c.S))
		lo := c.pull()
		c.PC = uint16(c.pull())<<8 | uint16(lo)
		c.poll()
		c.read(c.PC)
		c.PC++
	case 0x4c: // JMP abs
		lo := c.fetch()
		c.poll()
		c.PC = uint16(c.read(c.PC))<<8 | uint16(lo)
	case 0x6c: // JMP (abs), the pointer's high byte comes from the same page
		p := c.aAbs()
		lo := c.read(p)
		c.poll()
		c.PC = uint16(c.read(p&0xff00|(p+1)&0xff))<<8 | uint16(lo)
	case 0x08: // PHP
		c.read(c.PC)
		c.poll()
		c.push(c.P | FlagB | FlagU)
	case 0x48: // PHA
		c.read(c.PC)
		c.poll()
		c.push(c.A)
	case 0x28: // PLP
		c.read(c.PC)
		c.read(0x100 | uint16(c.S))
		c.poll()
		c.P = c.pull()&^(FlagB|FlagU) | c.P&(FlagB|FlagU)
	case 0x68: // PLA
		c.read(c.PC)
		c.read(0x100 | uint16(c.S))
		c.poll()
		c.A = c.pull()
		c.nz(c.A)
	case 0x93: // SHA (zp),Y
		c.unstable(c.aPtr(), c.Y, c.A&c.X)
	case 0x9f: // SHA abs,Y
		c.unstable(c.aAbs(), c.Y, c.A&c.X)
	case 0x9b: // TAS abs,Y
		c.S = c.A & c.X
		c.unstable(c.aAbs(), c.Y, c.S)
	case 0x9e: // SHX abs,Y
		c.unstable(c.aAbs(), c.Y, c.X)
	case 0x9c: // SHY abs,X
		c.unstable(c.aAbs(), c.X, c.Y)
	default:
		panic("mos6510: unhandled opcode")
	}
}
