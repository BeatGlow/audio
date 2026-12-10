package opl

var multiplier = [16]int{1, 2, 4, 6, 8, 10, 12, 14, 16, 18, 20, 20, 24, 24, 30, 30}
var scaleShift = [4]int{8, 1, 2, 0}

// Write updates a melodic chip register. The address is 0x000 to 0x0ff for
// register array 0 and 0x100 to 0x1ff for register array 1 of the YMF262.
// Unused register addresses are ignored.
func (c *Chip) Write(address uint16, value uint8) {
	if address <= 0xff {
		if c.variant == Y8950 && c.writeADPCM(uint8(address), value) {
			return
		}
		c.write(0, uint8(address), value)
		return
	}
	if c.variant != YMF262 || address > 0x1ff {
		return
	}
	if address == 0x105 {
		// NEW sits in register array 1 and selects OPL3 operation (S:
		// YMF262 datasheet 1994.11, page 6, register map, and page 12,
		// NEW).
		c.setNew(value&1 != 0)
		return
	}
	if !c.opl3 {
		// The datasheet says data is written to register array 1 (A1
		// high) with NEW set and is silent about NEW clear (YMF262
		// datasheet 1994.11, page 12, NEW). With NEW clear such data goes
		// to register array 0 (W: in Nuked OPL3, ymfm and MAME ymf262
		// renders a $1A0 write changes channel 1's pitch and a $1B0 write
		// keys it off; AdLibEmu, weight 0, drops the writes).
		c.write(0, uint8(address), value)
		return
	}
	switch address & 0xff {
	case 0x01, 0x02, 0x03, 0x08, 0xbd:
		// Register array 1 has only LSI TEST at $01 and nothing at $02,
		// $03, $08 and $BD (S: YMF262 datasheet 1994.11, page 6, register
		// map; W: a $1BD write with DAM set leaves a tremolo tone
		// unchanged in Nuked OPL3, ymfm, MAME ymf262 and AdLibEmu
		// renders).
		return
	}
	if address == 0x104 {
		c.setConnection(value)
		return
	}
	c.write(9, uint8(address), value)
}

// setConnection sets CONNECTION SEL ($104): bits 0 to 5 join channels 1
// and 4, 2 and 5, 3 and 6, 10 and 13, 11 and 14, 12 and 15 into
// four-operator channels (S: YMF262 datasheet 1994.11, page 14, CONNECTION
// SEL). The connection stays when NEW is cleared (W: Nuked OPL3, ymfm,
// MAME ymf262 and AdLibEmu render a four-operator note the same with and
// without $105 = 0 written while it sounds).
func (c *Chip) setConnection(value uint8) {
	c.connection = value & 0x3f
	for p := range 6 {
		first := p%3 + p/3*9
		role, secondRole := uint8(twoOp), uint8(twoOp)
		if c.connection>>p&1 != 0 {
			role, secondRole = quadFirst, quadSecond
		}
		if c.channels[first].role == quadFirst && role == twoOp {
			// The second channel's operators keep the frequency they
			// had in the four-operator channel until its own F-number or
			// block is written (C: follows the die-modelled reference
			// where the datasheet is silent; after $104 = 0 Nuked OPL3
			// renders OP3 and OP4 at the first channel's pitch, and at
			// the second channel's once $A3 and $B3 are written).
			second := &c.channels[first+3]
			second.frequency, second.octave = c.channels[first].frequency, c.channels[first].octave
		}
		c.channels[first].role = role
		c.channels[first+3].role = secondRole
		c.updateRates(first)
		c.updateRates(first + 3)
	}
	c.updateMix()
}

// setNew sets the YMF262's NEW bit.
func (c *Chip) setNew(on bool) {
	c.opl3 = on
	if on {
		c.active = len(c.channels)
	}
}

// write updates a register of the array whose first channel is base: 0
// for array 0, 9 for array 1.
func (c *Chip) write(base int, address, value uint8) {
	switch address {
	case 0x01:
		c.waveEnable = value&0x20 != 0
		for i := range c.channels {
			c.updateWaveform(&c.channels[i].modulator)
			c.updateWaveform(&c.channels[i].carrier)
		}
		return
	case 0x08:
		c.csm = value&0x80 != 0
		c.noteSelect = value&0x40 != 0
		for i := range c.channels {
			c.updateRates(i)
		}
		return
	case 0xbd:
		c.deepTremolo, c.deepVibrato = value&0x80 != 0, value&0x40 != 0
		c.setRhythm(value)
		return
	}
	index := int(address & 15)
	switch address & 0xf0 {
	case 0xa0, 0xb0, 0xc0:
		if index >= 9 {
			return
		}
		i := base + index
		ch := &c.channels[i]
		switch address & 0xf0 {
		case 0xa0:
			ch.fnumber = ch.fnumber&0x300 | int(value)
			ch.frequency, ch.octave = ch.fnumber, ch.block
		case 0xb0:
			keyOn := value&0x20 != 0
			ch.key = keyOn
			switch {
			case i >= 6 && i <= 8:
				c.keyRhythmChannels()
			case ch.role == twoOp:
				ch.modulator.setKey(keyOn)
				ch.carrier.setKey(keyOn)
			case ch.role == quadFirst:
				// KON of the first channel keys all four operators; the
				// second channel's KON does not key them (S: YMF262
				// datasheet 1994.11, page 7, B0 to B2 only; W: Nuked OPL3,
				// ymfm, MAME ymf262 and AdLibEmu render the note the same
				// with and without $B3 written, and release it when $B0
				// keys off while $B3 holds KON).
				second := &c.channels[i+3]
				ch.modulator.setKey(keyOn)
				ch.carrier.setKey(keyOn)
				second.modulator.setKey(keyOn)
				second.carrier.setKey(keyOn)
			}
			ch.block = int(value>>2) & 7
			ch.fnumber = int(value&3)<<8 | ch.fnumber&0xff
			ch.frequency, ch.octave = ch.fnumber, ch.block
			c.updateRates(i)
		case 0xc0:
			// Bits 4 to 7 select the YMF262 output channels A to D with
			// NEW set (S: YMF262 datasheet 1994.11, page 14, CHA to CHD).
			// With NEW clear they are ignored and every channel reaches
			// both sides (W: Nuked OPL3, ymfm, MAME ymf262 and AdLibEmu
			// output a channel with these bits clear on both sides). The
			// bits keep the NEW state of their write (C: follows the
			// die-modelled reference where the datasheet is silent;
			// Nuked OPL3 and MAME ymf262 renders show this, ymfm and
			// AdLibEmu apply the current NEW).
			ch.outputs = allOutputs
			if c.opl3 {
				ch.outputs = value >> 4
			}
			c.updateMix()
			ch.additive = value&1 != 0
			ch.feedback = 0
			if feedback := (value >> 1) & 7; feedback != 0 {
				ch.feedback = 9 - int(feedback)
			}
		}
		return
	}
	slot := int(address & 31)
	if slot >= 24 || slot%8 >= 6 {
		return
	}
	i := base + slot/8*3 + slot%8%3
	ch := &c.channels[i]
	op := &ch.modulator
	if slot%8 >= 3 {
		op = &ch.carrier
	}
	switch address & 0xe0 {
	case 0x20:
		op.tremolo = value&0x80 != 0
		op.vibrato = value&0x40 != 0
		op.sustainMode = value&0x20 != 0
		op.keyScaleRate = value&0x10 != 0
		op.multiplier = multiplier[value&15]
	case 0x40:
		op.scaleShift = scaleShift[value>>6]
		op.totalLevel = int(value&63) << 2
	case 0x60:
		op.attackRate, op.decayRate = int(value>>4), int(value&15)
	case 0x80:
		op.sustainLevel, op.releaseRate = int(value>>4), int(value&15)
		if op.sustainLevel == 15 {
			op.sustainLevel = 31
		}
		op.sustainLevel <<= 4
	case 0xe0:
		if c.variant == YM3526 || c.variant == Y8950 {
			// The YM3526 has no wave select register: its register map
			// ends at $C8 and every operator is a sine (S: YM3526 datasheet,
			// catalog LSI-2135260, page 7, register map). The Y8950 FM part
			// is equivalent to the YM3526 (S: Y8950 datasheet 1986.08,
			// page 1 features, page 6 FM sound generator, page 7 register
			// map). Writes to $E0 to $F5 are ignored.
			return
		}
		// Only bits 0 and 1 count, also on the YMF262 with NEW = 0 (W:
		// Nuked OPL3, ymfm, MAME ymf262 and AdLibEmu render wave select
		// 4 as 0 and 6 as 2 there). With NEW set the YMF262 has eight
		// waveforms (S: YMF262 datasheet 1994.11, page 1 and page 14,
		// WS). The waveform is kept as written when NEW changes later
		// (C: follows the die-modelled reference where the datasheet is
		// silent; Nuked OPL3, MAME ymf262 and AdLibEmu renders show this,
		// ymfm applies the current NEW).
		op.waveSelect = int(value & 3)
		if c.opl3 {
			op.waveSelect = int(value & 7)
		}
		c.updateWaveform(op)
	default:
		return
	}
	c.updateRates(i)
}
