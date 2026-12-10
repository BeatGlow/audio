package opl

import "math/bits"

// Rhythm mode ($BD bit 5) turns channels 7 to 9 (indices 6 to 8) into five
// rhythm instruments keyed by $BD bits 0 to 4 (S: YM3812 application
// manual, page 20, 3-1-10 and Table 3-9, and page 28, 5-4; YM3526 datasheet,
// catalog LSI-2135260, pages 4 and 5; Y8950 datasheet 1986.08, page 6;
// YMF262 datasheet 1994.11, page 11, RYT and its slot table). The bass
// drum uses both slots of channel 7 as FM, the tom tom is a sine on the
// first slot of channel 9, and the high hat, snare drum and top cymbal
// combine the channel 8 and 9 frequencies with white noise.
//
// The details the datasheets leave open follow Nuked OPL3 (C: follows the
// die-modelled reference where the datasheet is silent). Nuked covers the
// YM3812 and YMF262 only; the YM3526 and the Y8950 share their core, so
// they use the same rhythm logic.
const (
	rhythmHH  = 1 << iota // $BD bit 0, high hat
	rhythmTC              // bit 1, top cymbal
	rhythmTOM             // bit 2, tom tom
	rhythmSD              // bit 3, snare drum
	rhythmBD              // bit 4, bass drum
)

// setRhythm handles a write to $BD bits 0 to 5.
func (c *Chip) setRhythm(value uint8) {
	on := value&0x20 != 0
	if on && !c.rhythm {
		c.noise = noiseJump(c.noise, c.clock-c.noiseClock)
	}
	if !on && c.rhythm {
		c.noiseClock = c.clock
	}
	c.rhythm = on
	c.rhythmKeys = value & 0x1f
	c.keyRhythmChannels()
	c.updateMix()
}

// keyRhythmChannels keys the slots of channels 7 to 9. A slot is keyed while
// its channel's KON or, in rhythm mode, its rhythm bit is set (W: Nuked
// OPL3, MAME fmopl and AdLibEmu renders sound the high hat and the snare
// drum after $B7 KON in rhythm mode, and release a bass drum still keyed by
// bit 4 when bit 5 is cleared).
func (c *Chip) keyRhythmChannels() {
	keys := uint8(0)
	if c.rhythm {
		keys = c.rhythmKeys
	}
	bd, hh, tom := &c.channels[6], &c.channels[7], &c.channels[8]
	bd.modulator.setKey(bd.key || keys&rhythmBD != 0)
	bd.carrier.setKey(bd.key || keys&rhythmBD != 0)
	hh.modulator.setKey(hh.key || keys&rhythmHH != 0)
	hh.carrier.setKey(hh.key || keys&rhythmSD != 0)
	tom.modulator.setKey(tom.key || keys&rhythmTOM != 0)
	tom.carrier.setKey(tom.key || keys&rhythmTC != 0)
}

// mixRhythm mixes the channels in rhythm mode.
func (c *Chip) mixRhythm(channels []channel, tremolo int) (l, r float32) {
	for i := range channels {
		ch := &channels[i]
		var v int
		switch {
		case i >= 6 && i <= 8:
			continue
		case ch.role == twoOp:
			v = ch.sample(int(c.clock), c.vibratoClock, tremolo, c.deepVibrato)
		case ch.role == quadFirst:
			v = ch.sampleQuad(&channels[i+3], int(c.clock), c.vibratoClock, tremolo, c.deepVibrato)
		default:
			continue
		}
		s := float32(v)
		l += s * c.mixLeft[i]
		r += s * c.mixRight[i]
	}
	bd, hhsd, tomtc := c.sampleRhythm(tremolo)
	for i, v := range [3]int{bd, hhsd, tomtc} {
		s := float32(v)
		l += s * c.mixLeft[6+i]
		r += s * c.mixRight[6+i]
	}
	return min(max(l, -32768), 32767), min(max(r, -32768), 32767)
}

// sampleRhythm returns the outputs of channels 7, 8 and 9 in rhythm mode.
// Each rhythm instrument sounds at twice the level of a melodic channel's
// carrier (W: Nuked OPL3, MAME fmopl and AdLibEmu renders put the bass drum
// and the tom tom 6.0 dB above the same slots played as a melodic
// channel).
func (c *Chip) sampleRhythm(tremolo int) (bd, hhsd, tomtc int) {
	clock := int(c.clock)
	bdc, hhc, tomc := &c.channels[6], &c.channels[7], &c.channels[8]
	bd = 2 * bdc.sampleBassDrum(clock, c.vibratoClock, tremolo, c.deepVibrato)

	// The phases of these slots run whatever their envelopes do, as on
	// Nuked OPL3, so the high hat and top cymbal see each other's phase
	// even when only one is keyed. While rhythm mode is off a silent slot's
	// phase stands still, so a phase left from melodic use before rhythm
	// mode was set differs from Nuked's (C: emulating it would cost the
	// melodic path).
	hh, sd, tom, tc := &hhc.modulator, &hhc.carrier, &tomc.modulator, &tomc.carrier
	prevTC := int(tc.phase >> 10)
	step7, vib7 := hhc.frequency<<hhc.octave, 0
	if hh.vibrato || sd.vibrato {
		vib7 = hhc.vibratoStep(c.vibratoClock, c.deepVibrato)
	}
	step8, vib8 := tomc.frequency<<tomc.octave, 0
	if tom.vibrato || tc.vibrato {
		vib8 = tomc.vibratoStep(c.vibratoClock, c.deepVibrato)
	}
	hh.advancePhase(step7, vib7)
	sd.advancePhase(step7, vib7)
	tom.advancePhase(step8, vib8)
	tc.advancePhase(step8, vib8)
	a, b := int(hh.phase>>10), int(tc.phase>>10)
	hhNoise, sdNoise := noiseBits(c.noise)
	c.noise = noiseStep(c.noise)

	// The high hat, snare drum and top cymbal play fixed phases chosen by the
	// cymbal bit r, the noise and a8 (C: follows the die-modelled reference
	// where the datasheet is silent; Nuked OPL3 renders show only the levels
	// of these phases, high hat 7825 and 2585, snare drum 8169 and 25, top
	// cymbal 5793; MAME fmopl plays the top cymbal at phase 0x100, 3.0 dB
	// louder). The high hat sees the top cymbal phase of the previous sample
	// (C: follows the die-modelled reference where the datasheet is silent;
	// Nuked renders show this skew). With these, the four instruments match
	// Nuked renders within 26 to 33 steps RMS. Nuked renders output the high
	// hat and the tom tom one sample before the other channels; we do not
	// (C: that would delay every other channel).
	r := cymbalPhase(a, prevTC)
	hhPhase := r<<9 | 0x34
	if r^hhNoise != 0 {
		hhPhase = r<<9 | 0xd0
	}
	a8 := a >> 8 & 1
	sdPhase := a8<<9 | (a8^sdNoise)<<8
	r = cymbalPhase(a, b)
	tcPhase := r<<9 | 0x80

	hhsd = 2 * (hh.sampleAt(clock, tremolo, hhPhase) + sd.sampleAt(clock, tremolo, sdPhase))
	tomtc = 2 * (tom.sampleAt(clock, tremolo, int(tom.phase>>10)) + tc.sampleAt(clock, tremolo, tcPhase))
	return bd, hhsd, tomtc
}

// cymbalPhase is the phase sign bit shared by the high hat and the top
// cymbal: a is the high hat slot's phase, b the top cymbal slot's (C: follows
// the die-modelled reference where the datasheet is silent; the sign of both
// instruments in Nuked OPL3 renders fits (a2^a7) | (a3^b5) | (b3^b5) on every
// sample; in MAME fmopl renders the middle term is a3 alone).
func cymbalPhase(a, b int) int {
	return (a>>2^a>>7)&1 | (a>>3^b>>5)&1 | (b>>3^b>>5)&1
}

// sampleBassDrum runs channel 7 as the bass drum: an FM pair like a melodic
// channel (S: YM3812 application manual, page 28, 5-4). With CNT set the
// bass drum is the carrier alone (W: Nuked OPL3, MAME fmopl and AdLibEmu
// put it 6.0 dB above the melodic level of a lone carrier, against 6.5 dB
// for the FM pair).
func (ch *channel) sampleBassDrum(clock, vibratoClock, tremolo int, deepVibrato bool) int {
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
		modulator = 0
	}
	return ch.carrier.sample(clock, step, vibrato, tremolo, modulator, 0)
}

// advancePhase advances the phase of a rhythm slot by one sample.
func (o *operator) advancePhase(step, vibrato int) {
	if o.vibrato {
		step += vibrato
	}
	o.phase += uint32(step*o.multiplier) >> 1
}

// sampleAt runs the envelope of a rhythm slot whose phase was advanced by
// advancePhase and returns its output at the given 10-bit phase. Rhythm
// slots have no feedback.
func (o *operator) sampleAt(clock, tremolo, phase int) int {
	if o.stage == off {
		o.previous, o.beforePrevious = 0, 0
		return 0
	}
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

// The noise generator is a 23-stage shift register whose sequence satisfies
// v[m+23] = v[m] ^ v[m+14] and steps 36 times per sample, once per slot cycle
// of the YMF262. The high hat reads it three steps before the snare drum (C:
// follows the die-modelled reference where the datasheet is silent;
// Berlekamp-Massey on the noise of a Nuked OPL3 high hat render gives s[n] =
// s[n-1] ^ s[n-8] ^ s[n-9] ^ s[n-23] per sample, which is this register
// decimated by 36, and the snare drum noise is the same sequence 3/36 of a
// sample later). Bit j of the register is v[m+j], so one sample is four steps
// of nine.
const noisePeriod = 1<<23 - 1

// noiseSeed is the register at the first sample. The reset state cannot be
// read from the references, whose players shift it by two samples per
// register write; this one makes our noise match a Nuked OPL3 render of a
// YM3812 high hat sample for sample (C: follows the die-modelled reference
// where the datasheet is silent).
const noiseSeed = 0x5a1c42

// noiseBits returns the noise bits of the high hat and the snare drum.
func noiseBits(x uint32) (hh, sd int) {
	return int(x & 1), int(x >> 3 & 1)
}

func noiseStep(x uint32) uint32 {
	for range 4 {
		x = x>>9 | (x^x>>14)&0x1ff<<14
	}
	return x
}

// noiseJump advances the noise register by n samples.
func noiseJump(x uint32, n uint64) uint32 {
	n %= noisePeriod
	if n < 64 {
		for range n {
			x = noiseStep(x)
		}
		return x
	}
	// m is one sample as a matrix over GF(2): row i masks the bits of x
	// that sum to bit i of the next state.
	var m, p noiseMatrix
	for j := range 23 {
		next := noiseStep(1 << j)
		for i := range m {
			m[i] |= next >> i & 1 << j
		}
		p[j] = 1 << j
	}
	for ; n != 0; n >>= 1 {
		if n&1 != 0 {
			p = p.mul(&m)
		}
		m = m.mul(&m)
	}
	return p.apply(x)
}

type noiseMatrix [23]uint32

func (a *noiseMatrix) mul(b *noiseMatrix) noiseMatrix {
	var c noiseMatrix
	for i, row := range a {
		for j := range b {
			if row>>j&1 != 0 {
				c[i] ^= b[j]
			}
		}
	}
	return c
}

func (a *noiseMatrix) apply(x uint32) uint32 {
	var y uint32
	for i, row := range a {
		y |= uint32(bits.OnesCount32(row&x)&1) << i
	}
	return y
}
