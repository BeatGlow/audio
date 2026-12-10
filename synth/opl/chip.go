package opl

import "math"

// RateHz is the native chip sample rate in Hz with the ISA oscillator:
// [ClockHz] / 72.
const RateHz float64 = 157500000.0 / (11 * 288)

const (
	off = iota
	attack
	decay
	sustain
	release
)

type envelopeRate struct {
	shift, mask, increment int
	table                  [8]uint8
}

var rateTables = [4][8]uint8{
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

func (r *envelopeRate) advance(clock int) int {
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
	scaleShift, scaleLevel, baseLevel, multiplier      int
	waveSelect, waveform                               int // register value, waveform in use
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
	o.baseLevel = o.totalLevel + o.scaleLevel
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
	if o.stage == off {
		// A silent operator has no observable phase: key on resets it.
		o.previous, o.beforePrevious = 0, 0
		return 0
	}
	if o.vibrato {
		step += vibrato
	}
	o.phase += uint32(step*o.multiplier) >> 1
	level := o.level + o.baseLevel
	if o.tremolo {
		level += tremolo
	}
	if o.stage != sustain || !o.sustainMode {
		o.advanceEnvelope(clock)
	}
	if o.stage == off {
		o.previous, o.beforePrevious = 0, 0
		return 0
	}
	if feedback != 0 {
		modulation += (o.previous + o.beforePrevious) >> feedback
	}
	phase := int(o.phase>>10) + modulation
	if o.waveform >= 4 {
		return o.outputOPL3(phase, level)
	}
	offset := phase & 0xff
	if phase&0x100 != 0 {
		offset ^= 0xff
	}
	log := int(logSinTable[offset])
	if o.waveform == 1 && phase&0x200 != 0 || o.waveform == 3 && phase&0x100 != 0 {
		log = 0x1000
	}
	mix := uint(min(log+(level<<3), 0x1fff))
	value := int(uint32(expTable[mix&0xff])>>((mix>>8)&31)) * 2
	if o.waveform == 0 && phase&0x200 != 0 {
		value = ^value
	}
	o.previous, o.beforePrevious = value, o.previous
	return value
}

// outputOPL3 is the output of an operator on YMF262 waveform 4 to 7. It is
// kept out of line so the YM3812 waveforms stay fast.
//
//go:noinline
func (o *operator) outputOPL3(phase, level int) int {
	log, negative := opl3Wave(o.waveform, phase)
	mix := uint(min(log+(level<<3), 0x1fff))
	value := int(uint32(expTable[mix&0xff])>>((mix>>8)&31)) * 2
	if negative {
		value = ^value
	}
	o.previous, o.beforePrevious = value, o.previous
	return value
}

// opl3Wave returns the log attenuation and sign of YMF262 waveforms 4 to 7
// at a 10-bit phase. The shapes follow the YMF262 datasheet (S: 1994.11,
// page 14, WS): 4 is a sine at twice the frequency over the first half of
// the cycle, 5 its absolute value, both silent over the second half; 6 is a
// square wave and 7 a derived square wave whose level falls exponentially
// over each half. The levels follow the weighted references (W: Nuked OPL3,
// ymfm, MAME ymf262 and AdLibEmu agree with ours in level and harmonics,
// with and without feedback, and MAME ymf262 sample for sample within 86
// steps of 8192).
func opl3Wave(waveform, phase int) (log int, negative bool) {
	switch waveform {
	case 4, 5:
		if phase&0x200 != 0 {
			return 0x1000, false
		}
		offset := phase << 1 & 0xff
		if phase&0x80 != 0 {
			offset ^= 0xff
		}
		return int(logSinTable[offset]), waveform == 4 && phase&0x100 != 0
	case 6:
		return 0, phase&0x200 != 0
	default:
		offset := phase & 0x1ff
		negative = phase&0x200 != 0
		if negative {
			offset ^= 0x1ff
		}
		return offset << 3, negative
	}
}

// Channel roles: a two-operator channel, or the first or second channel of
// a YMF262 four-operator channel.
const (
	twoOp = iota
	quadFirst
	quadSecond
)

type channel struct {
	modulator, carrier operator
	// frequency and octave drive the operators; fnumber and block are the
	// registers. They differ only after a four-operator channel is split.
	frequency, octave int
	fnumber, block    int
	feedback          int
	additive          bool
	// key is KON, $B0 bit 5.
	key  bool
	role uint8
	// outputs holds the output bits ($C0 bits 4 to 7) as they took effect
	// when written: all four with NEW clear.
	outputs uint8
}

// vibratoStep returns the vibrato offset of the phase step.
func (ch *channel) vibratoStep(vibratoClock int, deepVibrato bool) int {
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
	return vibrato
}

func (ch *channel) sample(clock, vibratoClock, tremolo int, deepVibrato bool) int {
	if ch.modulator.stage == off && ch.carrier.stage == off {
		ch.modulator.previous, ch.modulator.beforePrevious = 0, 0
		ch.carrier.previous, ch.carrier.beforePrevious = 0, 0
		return 0
	}
	vibrato := 0
	if ch.modulator.vibrato || ch.carrier.vibrato {
		vibrato = ch.vibratoStep(vibratoClock, deepVibrato)
	}
	step := ch.frequency << ch.octave
	modulator := ch.modulator.sample(clock, step, vibrato, tremolo, 0, ch.feedback)
	if ch.additive {
		return modulator + ch.carrier.sample(clock, step, vibrato, tremolo, 0, 0)
	}
	return ch.carrier.sample(clock, step, vibrato, tremolo, modulator, 0)
}

// sampleQuad runs the four-operator channel made of ch and second. OP1 and
// OP2 are ch's slots, OP3 and OP4 second's. The frequency, key and OP1
// feedback come from ch; the CNT bits of both pick the connection (S:
// YMF262 datasheet 1994.11, page 7, four-operator register settings, and
// pages 12 and 13, CNT). Measured on the four connections, our output
// follows MAME ymf262 within an RMS of 4 to 51 steps of 8192 and AdLibEmu
// within 42 to 451; Nuked OPL3 agrees in level within 0.4 dB but differs
// by 119 to 604, and ymfm differs in level (U: sample timing and level
// beyond the datasheet's connections).
func (ch *channel) sampleQuad(second *channel, clock, vibratoClock, tremolo int, deepVibrato bool) int {
	op1, op2, op3, op4 := &ch.modulator, &ch.carrier, &second.modulator, &second.carrier
	if op1.stage == off && op2.stage == off && op3.stage == off && op4.stage == off {
		for _, op := range [4]*operator{op1, op2, op3, op4} {
			op.previous, op.beforePrevious = 0, 0
		}
		return 0
	}
	vibrato := 0
	if op1.vibrato || op2.vibrato || op3.vibrato || op4.vibrato {
		vibrato = ch.vibratoStep(vibratoClock, deepVibrato)
	}
	step := ch.frequency << ch.octave
	out1 := op1.sample(clock, step, vibrato, tremolo, 0, ch.feedback)
	switch {
	case !ch.additive && !second.additive:
		// OP1, OP2, OP3 and OP4 in series.
		out2 := op2.sample(clock, step, vibrato, tremolo, out1, 0)
		out3 := op3.sample(clock, step, vibrato, tremolo, out2, 0)
		return op4.sample(clock, step, vibrato, tremolo, out3, 0)
	case !ch.additive:
		// OP1 into OP2, plus OP3 into OP4.
		out2 := op2.sample(clock, step, vibrato, tremolo, out1, 0)
		out3 := op3.sample(clock, step, vibrato, tremolo, 0, 0)
		return out2 + op4.sample(clock, step, vibrato, tremolo, out3, 0)
	case !second.additive:
		// OP1, plus OP2, OP3 and OP4 in series.
		out2 := op2.sample(clock, step, vibrato, tremolo, 0, 0)
		out3 := op3.sample(clock, step, vibrato, tremolo, out2, 0)
		return out1 + op4.sample(clock, step, vibrato, tremolo, out3, 0)
	default:
		// OP1, plus OP2 into OP3, plus OP4.
		out2 := op2.sample(clock, step, vibrato, tremolo, 0, 0)
		out3 := op3.sample(clock, step, vibrato, tremolo, out2, 0)
		return out1 + out3 + op4.sample(clock, step, vibrato, tremolo, 0, 0)
	}
}

// Chip is an independent melodic chip instance: nine channels, or 18 on
// the YMF262 in OPL3 mode.
type Chip struct {
	variant Variant
	// active is the number of channels Sample runs: 9, or 18 once the
	// YMF262's NEW bit has been set. Channels 10 to 18 keep sounding when
	// NEW is cleared again (W: Nuked OPL3, ymfm and MAME ymf262 keep
	// channel 10 at its level after $105 = 0; AdLibEmu, weight 0, mutes
	// it).
	active int
	// opl3 is NEW, $105 bit 0 of the YMF262.
	opl3 bool
	// connection is CONNECTION SEL, $104 bits 0 to 5 of the YMF262.
	connection                           uint8
	noteSelect, deepTremolo, deepVibrato bool
	waveEnable                           bool
	// csm holds $08 bit 7. CSM speech synthesis is not emulated, so the
	// bit is stored and ignored (C: CSM is out of scope).
	csm bool
	// clock counts native samples since New.
	clock                     uint64
	tremoloClock, vibratoTick int
	vibratoClock              int
	filterDecay               float32
	filterLeft, filterRight   float32
	// gainLeft and gainRight are set by SetPan; mixLeft and mixRight
	// also apply the YMF262 output bits. mix picks how Sample mixes the
	// channels: mixMono while every mix gain is 1, mixPanned otherwise,
	// mixQuad with four-operator channels and mixRhythm in rhythm mode.
	gainLeft, gainRight [18]float32
	mixLeft, mixRight   [18]float32
	mix                 uint8
	// rhythm is $BD bit 5 and rhythmKeys $BD bits 0 to 4.
	rhythm     bool
	rhythmKeys uint8
	// noise is the rhythm noise register, current at sample noiseClock.
	// It only advances while rhythm mode is on and catches up when the
	// mode is set.
	noise      uint32
	noiseClock uint64
	// adpcm is the Y8950 ADPCM unit; its playing flag is the only state
	// Sample reads while it is idle.
	adpcm adpcm
	// channels comes last so the scalar fields above stay at small
	// offsets.
	channels [18]channel
}

// New initializes a chip of the given variant with all notes off.
func New(variant Variant) *Chip {
	chip := &Chip{variant: variant, active: 9, filterDecay: float32(math.Exp(-20 / RateHz)), noise: noiseSeed}
	for i := range chip.gainLeft {
		chip.gainLeft[i], chip.gainRight[i] = 1, 1
		chip.mixLeft[i], chip.mixRight[i] = 1, 1
	}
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
		ch.outputs = allOutputs
		chip.updateRates(i)
	}
	if variant == Y8950 {
		chip.adpcm = newADPCM()
	}
	return chip
}

// SetPan sets the output gains of a chip channel for the left and right
// side. Both start at 1, which leaves the mono mix untouched. Channels 9 to
// 17 are the YMF262's register array 1; channels outside 0 to 17 are
// ignored.
func (c *Chip) SetPan(channel int, left, right float32) {
	if channel < 0 || channel >= len(c.channels) {
		return
	}
	c.gainLeft[channel], c.gainRight[channel] = left, right
	c.updateMix()
}

// updateMix sets the mix gains of every channel from SetPan and the
// output bits.
func (c *Chip) updateMix() {
	panned := false
	for i := range c.channels {
		ch := &c.channels[i]
		outputs := ch.outputs
		switch ch.role {
		case quadFirst:
			outputs = quadOutputs(ch, &c.channels[i+3])
		case quadSecond:
			c.mixLeft[i], c.mixRight[i] = 1, 1
			continue
		}
		left, right := sides(outputs)
		c.mixLeft[i], c.mixRight[i] = 0, 0
		if left {
			c.mixLeft[i] = c.gainLeft[i]
		}
		if right {
			c.mixRight[i] = c.gainRight[i]
		}
		if c.mixLeft[i] != 1 || c.mixRight[i] != 1 {
			panned = true
		}
	}
	switch {
	case c.rhythm:
		c.mix = mixRhythm
	case c.connection != 0:
		c.mix = mixQuad
	case panned:
		c.mix = mixPanned
	default:
		c.mix = mixMono
	}
}

// Mixing modes of Sample.
const (
	mixMono = iota
	mixPanned
	mixQuad
	mixRhythm
)

// Output bits of $C0 bits 4 to 7, shifted down: channels A to D of the
// YMF262.
const (
	outputA uint8 = 1 << iota
	outputB
	outputC
	outputD
	allOutputs = outputA | outputB | outputC | outputD
)

// sides reports whether output bits reach the left and the right side. A
// is left and B is right (W: Nuked OPL3, ymfm and MAME ymf262 agree; the
// 1991.10 datasheet calls the bits STL and
// STR, the 1994.11 one CHA and CHB). C and D do not reach the stereo
// output (C: follows the die-modelled reference where the datasheet is
// silent; Nuked renders a channel with only C or only D silent on both
// sides; MAME
// ymf262 and AdLibEmu mix C into left and D into right, ymfm is silent).
func sides(outputs uint8) (left, right bool) {
	return outputs&outputA != 0, outputs&outputB != 0
}

// quadOutputs returns the output bits of a four-operator channel: those of
// its second channel (C: follows the die-modelled reference where the
// datasheet is silent; Nuked OPL3 and AdLibEmu renders show this, ymfm uses
// the first channel's bits and MAME ymf262 sends OP1 and OP2 to the first's
// and OP3 and OP4 to the second's; the datasheet lists both $C0 and $C3 for
// the channel).
func quadOutputs(first, second *channel) uint8 {
	return second.outputs
}

// Sample advances the chip by one native frame and returns the left and
// right side. Each side has its own DC filter.
func (c *Chip) Sample() (left, right float32) {
	tremolo := min(c.tremoloClock, 13440-c.tremoloClock) >> 8
	if !c.deepTremolo {
		tremolo >>= 2
	}
	var l, r float32
	channels := c.channels[:c.active]
	switch c.mix {
	case mixQuad:
		l, r = c.mixFour(channels, tremolo)
	case mixRhythm:
		l, r = c.mixRhythm(channels, tremolo)
	case mixPanned:
		for i := range channels {
			s := float32(channels[i].sample(int(c.clock), c.vibratoClock, tremolo, c.deepVibrato))
			l += s * c.mixLeft[i]
			r += s * c.mixRight[i]
		}
		l = min(max(l, -32768), 32767)
		r = min(max(r, -32768), 32767)
	default:
		mix := 0
		for i := range channels {
			mix += channels[i].sample(int(c.clock), c.vibratoClock, tremolo, c.deepVibrato)
		}
		l = float32(min(max(mix, -32768), 32767))
		r = l
	}
	if c.adpcm.playing {
		a := float32(c.adpcm.sample())
		l = min(max(l+a, -32768), 32767)
		r = min(max(r+a, -32768), 32767)
	}
	c.clock++
	c.tremoloClock = (c.tremoloClock + 1) % 13440
	c.vibratoTick++
	if c.vibratoTick == 1024 {
		c.vibratoTick = 0
		c.vibratoClock = (c.vibratoClock + 1) & 7
	}
	l, r = l/32768, r/32768
	c.filterLeft = float32(l*(1-c.filterDecay)) + c.filterLeft*c.filterDecay
	c.filterRight = float32(r*(1-c.filterDecay)) + c.filterRight*c.filterDecay
	return l - c.filterLeft, r - c.filterRight
}

// mixFour mixes the channels when some form four-operator channels.
func (c *Chip) mixFour(channels []channel, tremolo int) (l, r float32) {
	for i := range channels {
		ch := &channels[i]
		var v int
		switch ch.role {
		case twoOp:
			v = ch.sample(int(c.clock), c.vibratoClock, tremolo, c.deepVibrato)
		case quadFirst:
			v = ch.sampleQuad(&channels[i+3], int(c.clock), c.vibratoClock, tremolo, c.deepVibrato)
		default:
			continue
		}
		s := float32(v)
		l += s * c.mixLeft[i]
		r += s * c.mixRight[i]
	}
	return min(max(l, -32768), 32767), min(max(r, -32768), 32767)
}

// updateWaveform sets the waveform an operator uses from its wave select
// register. On the YM3812, wave select applies only while $01 bit 5 is set;
// otherwise the chip is fully compatible with the YM3526 and every operator
// is a sine (S: YM3812 application manual, page 9, 3-1-1, and page 20,
// 3-1-11). A wave select written while bit 5 is clear is kept and takes
// effect once the bit is set (U: the manual does not say whether such a
// write is stored; ymfm keeps it, MAME fmopl drops it and Nuked OPL3 has no
// bit 5, so the weighted references do not settle it). The YMF262 honours
// wave select whatever bit 5 says (W: Nuked OPL3, ymfm, MAME ymf262 and
// AdLibEmu all render wave select 1 with $01 = 0 as a half sine; the
// YMF262 datasheet lists $01 only as LSI TEST).
func (c *Chip) updateWaveform(op *operator) {
	op.waveform = op.waveSelect
	if c.variant == YM3812 && !c.waveEnable {
		op.waveform = 0
	}
}

// updateRates updates the envelope rates and key scale levels of channel
// i. The second channel of a four-operator channel takes the first's
// F-number and block (S: YMF262 datasheet 1994.11, page 7, A0 to A2 and B0
// to B2 only).
func (c *Chip) updateRates(i int) {
	ch := &c.channels[i]
	switch ch.role {
	case quadFirst:
		c.setRates(ch, ch)
		c.setRates(&c.channels[i+3], ch)
	case quadSecond:
		c.setRates(ch, &c.channels[i-3])
	default:
		c.setRates(ch, ch)
	}
}

func (c *Chip) setRates(ch, source *channel) {
	// The key scale rate number is BLOCK*2 plus one F-number bit chosen by
	// NTS (register 08h bit 6): NTS 0 takes bit 9, NTS 1 takes bit 8 (W:
	// Nuked OPL3 and MAME fmopl renders decay fast, -31.9 dB/s, with F-number
	// bit 9 set under NTS 0 and bit 8 set under NTS 1, and ours within 0.2
	// dB/s; the YM3812 manual 3-1-3 text states the opposite).
	keyBit := source.frequency >> 9
	if c.noteSelect {
		keyBit = source.frequency >> 8
	}
	noteScale := source.octave<<1 | keyBit&1
	levelScale := source.octave<<4 | source.frequency>>6
	ch.modulator.updateRates(noteScale, levelScale)
	ch.carrier.updateRates(noteScale, levelScale)
}
