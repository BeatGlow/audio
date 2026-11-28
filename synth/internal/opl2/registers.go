package opl2

var multiplier = [16]int{1, 2, 4, 6, 8, 10, 12, 14, 16, 18, 20, 20, 24, 24, 30, 30}
var scaleShift = [4]int{8, 1, 2, 0}

// Write updates a melodic OPL2 register. Unused register addresses are ignored.
func (c *Chip) Write(address, value uint8) {
	switch address {
	case 0x08:
		c.noteSelect = value&0x40 != 0
		for i := range c.channels {
			c.updateRates(&c.channels[i])
		}
		return
	case 0xbd:
		c.deepTremolo, c.deepVibrato = value&0x80 != 0, value&0x40 != 0
		return
	}
	index := int(address & 15)
	switch address & 0xf0 {
	case 0xa0, 0xb0, 0xc0:
		if index >= len(c.channels) {
			return
		}
		ch := &c.channels[index]
		switch address & 0xf0 {
		case 0xa0:
			ch.frequency = ch.frequency&0x300 | int(value)
		case 0xb0:
			keyOn := value&0x20 != 0
			ch.modulator.setKey(keyOn)
			ch.carrier.setKey(keyOn)
			ch.octave = int(value>>2) & 7
			ch.frequency = int(value&3)<<8 | ch.frequency&0xff
			c.updateRates(ch)
		case 0xc0:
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
	ch := &c.channels[slot/8*3+slot%8%3]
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
		op.waveform = int(value & 3)
	default:
		return
	}
	c.updateRates(ch)
}
