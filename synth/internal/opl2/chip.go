// Package opl2 renders the melodic mode of the Yamaha YM3812.
// The oscillator and envelope logic are adapted from st3play's Opal
// derivative. See LICENSE.st3play.
package opl2

import "math"

// Rate is the native OPL2 sample rate with the ISA oscillator.
const Rate = 157500000.0 / (11 * 288)

const (
	off = iota
	attack
	decay
	sustain
	release
)

type envelopeRate struct {
	shift, mask, increment int
	table                  [8]int
}

var rateTables = [4][8]int{
	{1, 0, 1, 0, 1, 0, 1, 0},
	{1, 0, 1, 0, 0, 0, 1, 0},
	{1, 0, 0, 0, 1, 0, 0, 0},
	{1, 0, 0, 0, 0, 0, 0, 0},
}

func makeRate(rate, scale int) envelopeRate {
	combined := rate*4 + scale
	high := combined >> 2
	shift := max(12-high, 0)
	increment := 1 << max(high-12, 0)
	if rate == 0 {
		increment = 0
	}
	return envelopeRate{
		shift:     shift,
		mask:      (1 << shift) - 1,
		increment: increment,
		table:     rateTables[combined&3],
	}
}

func (r envelopeRate) advance(clock int) int {
	if clock&r.mask != 0 {
		return 0
	}
	return r.increment >> r.table[(clock>>r.shift)&7]
}

type operator struct {
	keyOn, keyScaleRate, sustainMode, tremolo, vibrato bool
	level, totalLevel, stage, sustainLevel             int
	attackRate, decayRate, releaseRate                 int
	attack, decay, release                             envelopeRate
	scaleShift, scaleLevel, multiplier, waveform       int
	phase                                              uint32
	previous, beforePrevious                           int
}

func (o *operator) updateRates(noteScale, levelScale int) {
	if !o.keyScaleRate {
		noteScale >>= 2
	}
	o.attack = makeRate(o.attackRate, noteScale)
	o.decay = makeRate(o.decayRate, noteScale)
	o.release = makeRate(o.releaseRate, noteScale)
	if o.attackRate == 15 {
		o.attack.increment = 0xfff
	}
	o.scaleLevel = keyScaleTable[levelScale] >> o.scaleShift
}

func (o *operator) setKey(on bool) {
	if o.keyOn == on {
		return
	}
	o.keyOn = on
	if on {
		o.phase = 0
		o.stage = attack
		if o.attackRate == 15 {
			o.stage, o.level = decay, 0
		}
	} else if o.stage != off {
		o.stage = release
	}
}

func (o *operator) advanceEnvelope(clock int) {
	switch o.stage {
	case attack:
		o.level += (o.attack.advance(clock) * ^o.level) >> 3
		if o.level <= 0 {
			o.level, o.stage = 0, decay
		}
	case decay:
		o.level += o.decay.advance(clock)
		if o.level >= o.sustainLevel {
			o.level, o.stage = o.sustainLevel, sustain
		}
	case sustain, release:
		if o.stage == sustain && o.sustainMode {
			return
		}
		o.level += o.release.advance(clock)
		if o.level >= 0x1ff {
			o.level, o.stage = 0x1ff, off
		}
	}
}

func (o *operator) sample(clock, step, vibrato, tremolo, modulation, feedback int) int {
	if o.vibrato {
		step += vibrato
	}
	o.phase += uint32(step*o.multiplier) >> 1
	level := o.level + o.totalLevel + o.scaleLevel
	if o.tremolo {
		level += tremolo
	}
	o.advanceEnvelope(clock)
	if o.stage == off {
		o.previous, o.beforePrevious = 0, 0
		return 0
	}
	if feedback != 0 {
		modulation += (o.previous + o.beforePrevious) >> feedback
	}
	phase := int(o.phase>>10) + modulation
	offset := phase & 0xff
	if phase&0x100 != 0 {
		offset ^= 0xff
	}
	log := int(logSinTable[offset])
	if o.waveform == 1 && phase&0x200 != 0 || o.waveform == 3 && phase&0x100 != 0 {
		log = 0x1000
	}
	mix := min(log+(level<<3), 0x1fff)
	value := int(expTable[mix&0xff]>>(mix>>8)) * 2
	if o.waveform == 0 && phase&0x200 != 0 {
		value = ^value
	}
	o.previous, o.beforePrevious = value, o.previous
	return value
}

type channel struct {
	modulator, carrier operator
	frequency, octave  int
	feedback           int
	additive           bool
}

func (ch *channel) sample(clock, vibratoClock, tremolo int, deepVibrato bool) int {
	vibrato := ch.frequency >> 7
	if !deepVibrato {
		vibrato >>= 1
	}
	if vibratoClock&3 == 0 {
		vibrato = 0
	}
	if vibratoClock&1 != 0 {
		vibrato >>= 1
	}
	vibrato <<= ch.octave
	if vibratoClock&4 != 0 {
		vibrato = -vibrato
	}
	step := ch.frequency << ch.octave
	modulator := ch.modulator.sample(clock, step, vibrato, tremolo, 0, ch.feedback)
	if ch.additive {
		return modulator + ch.carrier.sample(clock, step, vibrato, tremolo, 0, 0)
	}
	return ch.carrier.sample(clock, step, vibrato, tremolo, modulator, 0)
}

// Chip is an independent nine-channel melodic OPL2 instance.
type Chip struct {
	channels                             [9]channel
	noteSelect, deepTremolo, deepVibrato bool
	clock                                uint16
	tremoloClock, vibratoTick            int
	vibratoClock                         int
	filterDecay, filterHistory           float32
}

// New initializes the chip with all notes off.
func New() Chip {
	chip := Chip{filterDecay: float32(math.Exp(-20 / Rate))}
	for i := range chip.channels {
		ch := &chip.channels[i]
		ch.modulator = operator{
			level:      0x1ff,
			multiplier: 1,
		}
		ch.carrier = operator{
			level:      0x1ff,
			multiplier: 1,
		}
		chip.updateRates(ch)
	}
	return chip
}

// Active reports whether any operator is sounding or releasing.
func (c *Chip) Active() bool {
	for i := range c.channels {
		if ch := &c.channels[i]; ch.modulator.stage != off || ch.carrier.stage != off {
			return true
		}
	}
	return false
}

// Sample advances the chip by one native frame.
func (c *Chip) Sample() float32 {
	tremolo := min(c.tremoloClock, 13440-c.tremoloClock) >> 8
	if !c.deepTremolo {
		tremolo >>= 2
	}
	mix := 0
	for i := range c.channels {
		mix += c.channels[i].sample(int(c.clock), c.vibratoClock, tremolo, c.deepVibrato)
	}
	c.clock++
	c.tremoloClock = (c.tremoloClock + 1) % 13440
	c.vibratoTick++
	if c.vibratoTick == 1024 {
		c.vibratoTick = 0
		c.vibratoClock = (c.vibratoClock + 1) & 7
	}
	value := float32(min(max(mix, -32768), 32767)) / 32768
	c.filterHistory = value*(1-c.filterDecay) + c.filterHistory*c.filterDecay
	return value - c.filterHistory
}

func (c *Chip) updateRates(ch *channel) {
	keyBit := ch.frequency >> 8
	if c.noteSelect {
		keyBit >>= 1
	}
	noteScale := ch.octave<<1 | keyBit&1
	levelScale := ch.octave<<4 | ch.frequency>>6
	ch.modulator.updateRates(noteScale, levelScale)
	ch.carrier.updateRates(noteScale, levelScale)
}
