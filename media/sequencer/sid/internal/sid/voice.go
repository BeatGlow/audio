package sid

// Control register bits.
const (
	ctrlGate = 1 << iota
	ctrlSync
	ctrlRing
	ctrlTest
)

// Waveform selection bits, control register bits 4 to 7 shifted down.
const (
	SelTriangle = 1 << iota
	SelSawtooth
	SelPulse
	SelNoise
)

const (
	accMask   = 0xffffff
	accMSB    = 1 << 23
	lfsrMask  = 0x7fffff
	lfsrReset = 0x7ffffe // the register after reset, as the reference shows it
	noiseClk  = 19       // accumulator bit whose rising edge clocks the LFSR
)

// noiseTaps lists the LFSR bits driving waveform output bits 11 down to 4
// (W: SID_schematics wiki, Noise-Generator page). The low 4 output bits
// are zero.
var noiseTaps = [8]uint{20, 18, 14, 11, 9, 5, 2, 0}

// voice is the oscillator, noise register and envelope of one voice.
type voice struct {
	acc     uint32 // 24-bit phase accumulator
	freq    uint16
	pw      uint16 // 12-bit pulse width
	ctrl    byte
	lfsr    uint32 // 23-bit noise shift register
	testCnt uint32 // cycles test has been held, up to the end of the refill
	env     envelope

	prev     uint32 // accumulator before the last clock
	prev2    uint32 // accumulator before that
	sawReg   uint16 // 8580 sawtooth register, loaded while sawtooth was selected in the previous clock
	triReg   uint16 // 8580 triangle register, likewise
	pulseReg uint16 // pulse output of the last clock: 0 or 0xfff
	pwSnap   uint16 // pulse width during the last clock
	lastCtrl byte   // control register during the last clock
	holdVal  uint16 // output held after the waveform selection became 0
	relShift bool   // test was released: the register shifts at the next clock
	holdAge  uint32 // clocks since the selection became 0, while holdVal is nonzero

	msbClr   bool   // the accumulator MSB is cleared at the next step (6581 combined sawtooth)
	pullPend bool   // the register is pulled down by pullOut at the next step (fitted combiner)
	pullOut  uint16 // output of the last cycle of a combined noise waveform
}

// accReset is the accumulator after reset. The reference chip shows
// this value through the sawtooth, triangle and pulse outputs before the
// oscillator is first reset with the test bit.
const accReset = 0x555555

// reset puts the oscillator and the noise register into the reset state.
func (v *voice) reset() {
	*v = voice{acc: accReset, prev: accReset, prev2: accReset, sawReg: accReset >> 12, triReg: accReset >> 12, lfsr: lfsrReset,
		pulseReg: 0xfff}
	v.env.state, v.env.pstate = stateRelease, stateRelease
	v.env.level = envReset
	v.env.rate = envResetRate
	v.env.setRates()
	v.env.expP = 1
}

// holdDone drops the held output once every bit has decayed.
func (v *voice) holdDone(m Model) {
	if v.holdAge >= params[m].holdEnd() {
		v.holdVal, v.holdAge = 0, 0
	}
}

// clockOutputs updates the registered outputs for one clock. before is the
// accumulator before the clock and ring that of the ring modulation source.
func (v *voice) clockOutputs(m Model, before, ring uint32) {
	v.prev2, v.prev = v.prev, before
	if v.ctrl&ctrlTest != 0 || uint16(before>>12) >= v.pwSnap {
		v.pulseReg = 0xfff
	} else {
		v.pulseReg = 0
	}
	v.pwSnap = v.pw
	sel := v.ctrl >> 4
	if m == Model8580 {
		v.loadRegs(before, ring)
	}
	v.lastCtrl = v.ctrl
	if sel == 0 && v.holdVal != 0 {
		v.holdAge++
		v.holdDone(m)
	}
}

// loadRegs loads the 8580 sawtooth and triangle registers from the
// accumulator before the clock, for the waveforms that were selected in the
// previous clock.
func (v *voice) loadRegs(before, ring uint32) {
	if v.lastCtrl&(SelTriangle<<4) != 0 {
		v.triReg = triangle(before, ringIn(ring, v.lastCtrl))
	}
	if v.lastCtrl&(SelSawtooth<<4) != 0 {
		v.sawReg = uint16(before >> 12)
	}
	// The two registers are one on the 8580: a lone waveform loads both,
	// so the other one shows it after a change of selection.
	switch (v.lastCtrl >> 4) & (SelTriangle | SelSawtooth) {
	case SelTriangle:
		v.sawReg = v.triReg
	case SelSawtooth:
		v.triReg = v.sawReg
	}
}

// ringIn returns the value that is XORed into the triangle for ring
// modulation from a source accumulator: its complement, as the reference
// shows (the triangle inverts while the source MSB is 0), or 0 without ring
// modulation.
func ringIn(src uint32, ctrl byte) uint32 {
	if ctrl&ctrlRing == 0 {
		return 0
	}
	return ^src & accMask
}

// rising reports a rising edge of the noise clock bit from accumulator
// value a to b.
func rising(a, b uint32) bool { return ^a&b&(1<<noiseClk) != 0 }

// lfsrNow returns the noise register as the waveform sees it: the register
// itself, or while test is held the register with the refill so far.
func (c *Chip) lfsrNow(v *voice) uint32 {
	if v.ctrl&ctrlTest != 0 {
		return fillLFSR(v.lfsr, v.testCnt, &c.par)
	}
	return v.lfsr
}

// fillLFSR returns the noise register s after test has been held for d
// cycles. The register fills with ones from the bottom up (fitted to
// measurements; the reference refills bit by bit while test is set, the
// documentation only says the register is reset): bit 1 after fillBit1, a
// bit whose lower neighbour is set at fillStart, and every further bit of a
// run of zeros fillStep later. Bit 0 follows at fillStart plus two steps.
func fillLFSR(s, d uint32, p *modelParams) uint32 {
	if d >= p.fillDone() {
		return lfsrMask
	}
	r := s
	if d >= p.fillBit1 {
		r |= 2
	}
	at := p.fillStart + 2*p.fillStep
	if s&2 != 0 {
		at = p.fillStart // bit 1 was set from the start
	}
	if d >= at {
		r |= 1
	}
	for b := 2; b < 23; b++ {
		if s>>b&1 != 0 {
			continue
		}
		k := uint32(0) // zeros between this bit and the seed below
		j := b - 1
		for j > 1 && s>>j&1 == 0 {
			j--
			k++
		}
		if d >= p.fillStart+k*p.fillStep {
			r |= 1 << b
		}
	}
	return r
}

// nextFill returns the number of cycles until the refill of the noise
// register changes it after test has been held for d cycles, or 0 when the
// refill is complete.
func (p *modelParams) nextFill(d uint32) uint32 {
	if d >= p.fillDone() {
		return 0
	}
	best := p.fillDone()
	try := func(t uint32) {
		if t > d && t < best {
			best = t
		}
	}
	try(p.fillBit1)
	for k := uint32(0); k < 24; k++ {
		try(p.fillStart + k*p.fillStep)
	}
	return best - d
}

// noiseCombined reports a waveform selection of noise with another
// waveform, which writes the register back at every step.
func (v *voice) noiseCombined() bool {
	sel := v.ctrl >> 4
	return sel&SelNoise != 0 && sel&^SelNoise != 0
}

// msbPull reports a sawtooth selected together with another waveform. On
// the 6581 the sawtooth MSB line is the oscillator MSB adder output, so a
// combined waveform that pulls the line low clears the accumulator MSB
// (W: libsidplayfp combined-waveforms README; VICE bug 1887).
func (v *voice) msbPull() bool {
	sel := v.ctrl >> 4
	return sel&SelSawtooth != 0 && sel&^SelSawtooth != 0
}

// lfsrNext shifts the noise register once: bit 0 receives bit 22 XOR bit 17
// (W: SID_schematics wiki, Noise-Generator page; polynomial x^23 + x^18 + 1,
// period 2^23-1).
func lfsrNext(s uint32) uint32 {
	return ((s << 1) & lfsrMask) | (((s >> 22) ^ (s >> 17)) & 1)
}

// lfsrAdvance shifts the noise register n times, equal to n calls of
// lfsrNext. Up to 18 shifts at once, the bits that enter are XORs of bits
// that are in the register already: shift k inserts bit 23-k xor bit 18-k.
func lfsrAdvance(s uint32, n uint64) uint32 {
	for ; n >= 18; n -= 18 {
		s = (s<<18)&lfsrMask | ((s>>5)^s)&(1<<18-1)
	}
	if n > 0 {
		m := uint(n)
		s = (s<<m)&lfsrMask | ((s>>(23-m))^(s>>(18-m)))&(1<<m-1)
	}
	return s
}

// noiseOut returns the 12-bit noise waveform of a register value, the bits
// of [noiseTaps] in order from output bit 11.
func noiseOut(s uint32) uint16 {
	return uint16((s>>20&1)<<11 | (s>>18&1)<<10 | (s>>14&1)<<9 | (s>>11&1)<<8 |
		(s>>9&1)<<7 | (s>>5&1)<<6 | (s>>2&1)<<5 | (s&1)<<4)
}

// noiseSpread[b] has the LFSR bit of every tap whose output bit is set in
// b, where bit 7 of b is the output bit 11.
var noiseSpread = func() (t [256]uint32) {
	for b := range t {
		for k, tap := range noiseTaps {
			if b>>(7-uint(k))&1 != 0 {
				t[b] |= 1 << tap
			}
		}
	}
	return
}()

// noiseTapMask has the LFSR bits of all taps.
const noiseTapMask = 1<<20 | 1<<18 | 1<<14 | 1<<11 | 1<<9 | 1<<5 | 1<<2 | 1

// pullLow clears the LFSR bits whose waveform output bit is 0. This is the
// write-back of a combined waveform that includes noise (W: SID_schematics
// wiki, Noise-Generator page; libsidplayfp combined-waveforms README; VICE
// bug 746).
func pullLow(s uint32, out uint16) uint32 {
	return s & (^uint32(noiseTapMask) | noiseSpread[out>>4&0xff])
}

// crossIn returns the number of cycles until the rising edge of the given
// bit, for an accumulator a growing by f>0 per cycle. Edges of a bit are at
// 2^bit + j*2^(bit+1) in unwrapped accumulator terms. f is below 2^16, so a
// step never skips a high phase of the bit.
func crossIn(a uint32, f uint32, bit uint) uint64 {
	half := uint64(1) << bit
	x := ((uint64(a)+half)>>(bit+1)+1)<<(bit+1) - half
	return (x - uint64(a) + uint64(f) - 1) / uint64(f)
}

// crossCount returns the rising edges of the bit during n cycles.
func crossCount(a uint32, f uint32, n uint64, bit uint) uint64 {
	half := uint64(1) << bit
	return (uint64(a)+n*uint64(f)+half)>>(bit+1) - (uint64(a)+half)>>(bit+1)
}

// Waves holds the individual waveform values of one voice for a [Combiner].
// Triangle includes ring modulation. Unselected waveforms are still filled.
type Waves struct {
	Triangle, Sawtooth, Pulse, Noise uint16
}

// Combiner computes the output of a voice with more than one waveform
// selected. sel is the Sel* bits. Single waveforms bypass it. The default is
// [CombineFitted].
type Combiner func(m Model, sel uint8, w Waves) uint16

// CombineAND is the [Combiner] of the datasheet: the bitwise AND of the
// selected waveforms. Real chips differ, see [CombineFitted].
func CombineAND(_ Model, sel uint8, w Waves) uint16 {
	r := uint16(0xfff)
	if sel&SelTriangle != 0 {
		r &= w.Triangle
	}
	if sel&SelSawtooth != 0 {
		r &= w.Sawtooth
	}
	if sel&SelPulse != 0 {
		r &= w.Pulse
	}
	if sel&SelNoise != 0 {
		r &= w.Noise
	}
	return r
}

// wave returns the 12-bit waveform output of voice i. With writeBack set,
// a combined waveform that includes noise pulls the LFSR bits low.
func (c *Chip) wave(i int, writeBack bool) uint16 {
	v := &c.v[i]
	sel := v.lastCtrl >> 4
	if sel == 0 {
		return c.par.holdAt(v.holdVal, v.holdAge)
	}
	var w Waves
	if c.model == Model8580 {
		if sel&SelTriangle != 0 {
			w.Triangle = v.triReg
		}
		if sel&SelSawtooth != 0 {
			w.Sawtooth = v.sawReg
		}
	} else {
		a := v.acc
		if sel&SelTriangle != 0 {
			w.Triangle = triangle(a, ringIn(c.v[(i+2)%3].acc, v.lastCtrl))
		}
		if sel&SelSawtooth != 0 {
			w.Sawtooth = uint16(a >> 12)
		}
	}
	if sel&SelPulse != 0 {
		w.Pulse = v.pulseReg
	}
	if sel&SelNoise != 0 {
		w.Noise = noiseOut(c.lfsrNow(v))
	}
	if sel&(sel-1) == 0 {
		switch sel {
		case SelTriangle:
			return w.Triangle
		case SelSawtooth:
			return w.Sawtooth
		case SelPulse:
			return w.Pulse
		}
		return w.Noise
	}
	out := c.combine(c.model, sel, w) & 0xfff
	if writeBack && sel&SelNoise != 0 {
		v.lfsr = pullLow(v.lfsr, out)
	}
	return out
}
