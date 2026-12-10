package stm

var vibratoWave = [...]int{0, 24, 49, 74, 97, 120, 141, 161, 180, 197, 212, 224, 235, 244, 250, 253,
	255, 253, 250, 244, 235, 224, 212, 197, 180, 161, 141, 120, 97, 74, 49, 24,
	0, -24, -49, -74, -97, -120, -141, -161, -180, -197, -212, -224, -235, -244, -250, -253,
	-255, -253, -250, -244, -235, -224, -212, -197, -180, -161, -141, -120, -97, -74, -49, -24}

func (c *channel) applyEffect(command uint8, rate, remaining int, driver Driver) {
	switch {
	case command == 9:
		c.applyTremor()
	case command == 10 && driver != ST22:
		c.applyArpeggio(remaining, rate, driver)
	case driver != ST23 && command >= 4 && command <= 6:
		c.slide(command, rate, driver)
	default:
		c.tremor, c.tremorOn = 0, true
		switch command {
		case 7:
			c.tonePortamento(rate, driver)
		case 8:
			c.applyVibrato(rate, driver)
		default:
			c.vibrato = 0
			if driver == ST23 {
				c.apply23Effect(command, rate)
			}
		}
	}
}

func (c *channel) slide(command uint8, rate int, driver Driver) {
	switch command {
	case 4:
		if down := uint16(c.parameter & 15); down != 0 {
			c.volume -= min(c.volume, down)
		} else {
			c.volume = min(64, c.volume+uint16(c.parameter>>4))
		}
	case 5:
		c.period += 10 * uint16(c.parameter)
		c.updateStep(rate, driver)
	case 6:
		c.period -= 10 * uint16(c.parameter)
		c.updateStep(rate, driver)
	}
}

func (c *channel) applyTremor() {
	if c.tremor != 0 {
		c.tremor--
		return
	}
	c.tremorOn = !c.tremorOn
	if c.tremorOn {
		c.volume, c.tremor = c.baseVolume, c.parameter>>4
	} else {
		c.volume, c.tremor = 0, c.parameter&15
	}
}

func (c *channel) applyArpeggio(remaining, rate int, driver Driver) {
	var add uint8
	if driver == ST224 {
		if remaining < 3 {
			add = c.parameter & 15
		}
	} else {
		switch remaining % 3 {
		case 0:
			add = c.parameter & 15
		case 2:
			add = c.parameter >> 4
		}
	}
	octave, key := c.lastNote&0xf0, c.lastNote&15
	key += add
	if key >= 11 {
		key -= 12
		octave += 16
	}
	c.period = c.tunedPeriod(octave|key, driver)
	c.target = c.period
	c.updateStep(rate, driver)
}

func (c *channel) tonePortamento(rate int, driver Driver) {
	if driver == ST23 {
		c.parameter = c.portaMemory()
	}
	if c.period == c.target {
		return
	}
	step := 10 * uint16(c.parameter)
	if driver == ST23 {
		value, target := int16(c.period), int16(c.target)
		if value > target {
			value = max(value-int16(step), target)
		} else {
			value = min(value+int16(step), target)
		}
		c.period = uint16(value)
	} else if c.period > c.target {
		c.period = max(c.period-step, c.target)
	} else {
		c.period = min(c.period+step, c.target)
	}
	c.updateStep(rate, driver)
}

func (c *channel) portaMemory() uint8 {
	if c.parameter != 0 {
		c.portaParam = c.parameter
	}
	return c.portaParam
}

func (c *channel) applyVibrato(rate int, driver Driver) {
	shift := uint(6)
	if driver == ST23 {
		if c.parameter != 0 {
			c.vibratoParam = c.parameter
		}
		c.parameter = c.vibratoParam
		shift = 7
	}
	delta := 10 * ((vibratoWave[c.vibrato>>1] * int(c.parameter&15)) >> shift)
	c.period = uint16(int(c.target) + delta)
	c.vibrato = (c.vibrato + (c.parameter>>4)*2) & 0x7e
	c.updateStep(rate, driver)
}

func (c *channel) apply23Effect(command uint8, rate int) {
	switch command {
	case 5, 6:
		c.slide(command, rate, ST23)
	case 11:
		c.slide(4, rate, ST23)
		c.parameter = c.vibratoParam
		c.applyVibrato(rate, ST23)
	case 15:
		c.slide(4, rate, ST23)
		c.parameter = c.portaParam
		c.tonePortamento(rate, ST23)
	default:
		if c.period != c.target {
			c.period = c.target
			c.updateStep(rate, ST23)
		}
		if command == 4 {
			c.slide(command, rate, ST23)
		}
	}
}
