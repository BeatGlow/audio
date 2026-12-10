package sid

import (
	"math"
	"reflect"
)

// Register numbers.
const (
	regFilterLo  = 0x15 // cutoff bits 0-2
	regFilterHi  = 0x16 // cutoff bits 3-10
	regResRoute  = 0x17
	regModeVol   = 0x18
	regPotX      = 0x19
	regPotY      = 0x1a
	regOsc3      = 0x1b
	regEnv3      = 0x1c
	voiceRegs    = 7
	maxEventTime = math.MaxUint64
)

// Chip is one SID. It implements the c64.SID interface.
type Chip struct {
	model   Model
	par     modelParams
	combine Combiner
	mixer   Mixer

	andCombine bool // combine is CombineAND, so runs may AND whole arrays
	fitted     bool // combine is CombineFitted, so runs may look up whole arrays
	fit        *[16]*[4096]uint16

	now    uint64 // cycles clocked
	v      [3]voice
	regs   [NumRegs]byte
	potX   byte
	potY   byte
	bus    byte   // value on the data bus
	pend   bool   // a voice has a write-back for the next cycle (flushPending)
	busEnd uint64 // cycle at which the bus value has decayed

	frame Frame
	blk   Block
	scr   *scratch
}

// New returns a chip of the given model in the reset state, with the
// [CombineFitted] combiner and the [AnalogMixer] for the model (PAL clock;
// call [AnalogMixer.SetClock] on a mixer of your own for NTSC). [LinearMixer]
// is available through [Chip.SetMixer].
func New(m Model) *Chip {
	c := &Chip{model: m, par: params[m], mixer: NewAnalogMixer(m), scr: new(scratch)}
	c.SetCombiner(nil)
	c.Reset()
	return c
}

// Reset returns the chip to power-on state and cycle 0. The combiner and
// the mixer are kept.
func (c *Chip) Reset() {
	c.now = 0
	for i := range c.v {
		c.v[i].reset()
	}
	c.regs = [NumRegs]byte{}
	c.potX, c.potY = 0xff, 0xff
	c.bus, c.busEnd = 0, 0
	c.frame = Frame{Model: c.model, Regs: &c.regs}
}

// Model returns the chip model.
func (c *Chip) Model() Model { return c.model }

// SetCombiner replaces the combined waveform function. Nil restores the
// default, [CombineFitted]. [CombineAND] and [CombineFitted] get the array
// paths of the block generator. The 6581 oscillator MSB write-back belongs
// to [CombineFitted] and is off with any other combiner.
func (c *Chip) SetCombiner(f Combiner) {
	if f == nil {
		f = CombineFitted
	}
	p := reflect.ValueOf(f).Pointer()
	c.andCombine = p == reflect.ValueOf(CombineAND).Pointer()
	c.fitted = p == reflect.ValueOf(CombineFitted).Pointer()
	c.fit = nil
	if c.fitted {
		c.fit = fitTables(c.model)
	}
	c.combine = f
}

// SetMixer replaces the output mixer. Nil restores [LinearMixer].
func (c *Chip) SetMixer(m Mixer) {
	if m == nil {
		m = LinearMixer{}
	}
	c.mixer = m
}

// SetPot sets the values read from POTX ($19) and POTY ($1A).
func (c *Chip) SetPot(x, y byte) { c.potX, c.potY = x, y }

// Cycle returns the number of cycles clocked so far.
func (c *Chip) Cycle() uint64 { return c.now }

// Phase returns the 24-bit accumulator of voice i (0 to 2).
func (c *Chip) Phase(i int) uint32 { return c.v[i].acc }

// Wave returns the 12-bit waveform output of voice i at the current cycle.
func (c *Chip) Wave(i int) uint16 { return c.wave(i, false) }

// Envelope returns the 8-bit envelope level of voice i.
func (c *Chip) Envelope(i int) uint8 { return c.v[i].env.level }

// LFSR returns the 23-bit noise register of voice i.
func (c *Chip) LFSR(i int) uint32 { return c.lfsrNow(&c.v[i]) }

// Read returns a register at the given CPU cycle. Registers $19 to $1C are
// readable; the value read also goes onto the bus and restarts its decay.
// The other registers return the bus value until it decays, then 0. Each
// such read halves the time the bus value has left. The decay time depends
// on the model (see modelParams).
func (c *Chip) Read(reg byte, cycle uint64) byte {
	c.advance(cycle)
	var v byte
	switch reg & 0x1f {
	case regPotX:
		v = c.potX
	case regPotY:
		v = c.potY
	case regOsc3:
		v = byte(c.wave(2, false) >> 4)
	case regEnv3:
		v = c.v[2].env.level
	default:
		if cycle >= c.busEnd {
			return 0
		}
		c.busEnd = cycle + (c.busEnd-cycle)/2
		return c.bus
	}
	c.bus, c.busEnd = v, cycle+uint64(c.par.busDecay)
	return v
}

// Write stores a register at the given CPU cycle. The write acts from the
// step of that cycle on.
func (c *Chip) Write(reg byte, v byte, cycle uint64) {
	c.advance(cycle)
	reg &= 0x1f
	c.bus, c.busEnd = v, cycle+uint64(c.par.busDecay)
	if reg >= NumRegs {
		return
	}
	c.regs[reg] = v
	if reg < regFilterLo {
		vo := &c.v[reg/voiceRegs]
		switch reg % voiceRegs {
		case 0, 1:
			r := c.regs[reg/voiceRegs*voiceRegs:]
			vo.freq = uint16(r[0]) | uint16(r[1])<<8
		case 2, 3:
			r := c.regs[reg/voiceRegs*voiceRegs:]
			vo.pw = uint16(r[2]) | uint16(r[3]&0xf)<<8
		case 4:
			vo.setCtrl(v, &c.par)
		case 5:
			vo.env.write(wAD, v)
		case 6:
			vo.env.write(wSR, v)
		}
		return
	}
	f := &c.frame
	f.Cutoff = uint16(c.regs[regFilterLo]&7) | uint16(c.regs[regFilterHi])<<3
	f.Resonance = c.regs[regResRoute] >> 4
	f.Route = c.regs[regResRoute] & 0xf
	f.Mode = c.regs[regModeVol] >> 4
	f.Volume = c.regs[regModeVol] & 0xf
}

// setCtrl writes the control register: gate edges start attack or release;
// changing test restarts the noise refill count. The accumulator is cleared
// by the next clock, not by the write.
func (v *voice) setCtrl(n byte, par *modelParams) {
	old := v.ctrl
	v.ctrl = n
	if (n^old)&ctrlGate != 0 {
		v.env.write(wGate, n&ctrlGate)
	}
	if (n^old)&ctrlTest != 0 {
		if old&ctrlTest != 0 {
			v.lfsr = fillLFSR(v.lfsr, v.testCnt, par)
			v.relShift = true
		}
		if old&ctrlTest == 0 {
			// Setting test cancels the noise clocks in flight.
			bit := v.acc & (1 << noiseClk)
			v.prev2 = v.prev2&^(1<<noiseClk) | bit
			v.prev = v.prev&^(1<<noiseClk) | bit
		}
		v.testCnt = 0
	}
}

// Clock advances the chip by n cycles without output.
func (c *Chip) Clock(n uint64) { c.advance(c.now + n) }

// ClockTo advances the chip to the given cycle. Earlier cycles are ignored.
func (c *Chip) ClockTo(cycle uint64) { c.advance(cycle) }

// Frame returns the digital state at the current cycle. The pointer is
// reused by later calls.
func (c *Chip) Frame() *Frame {
	c.fill(&c.frame)
	return &c.frame
}

func (c *Chip) fill(f *Frame) {
	f.Cycle = c.now
	for i := range c.v {
		w := c.wave(i, false)
		e := c.v[i].env.level
		f.Wave[i], f.Env[i] = w, e
		f.Voice[i] = uint32(w) * uint32(e)
		f.Oscillator[i] = c.v[i].acc
	}
}

// advance catches up to the given cycle.
func (c *Chip) advance(to uint64) {
	if to <= c.now {
		return
	}
	c.jump(to - c.now)
	c.now = to
}

// step clocks one cycle. The cycle count is kept by the caller.
func (c *Chip) step() {
	c.flushPending()
	var prev, prev1, nat [3]uint32
	for i := range c.v {
		v := &c.v[i]
		prev[i], prev1[i] = v.acc, v.prev
		if v.ctrl>>4 == 0 && v.lastCtrl>>4 != 0 {
			v.holdVal, v.holdAge = c.wave(i, false), 0
		}
		if v.ctrl&ctrlTest != 0 {
			if done := c.par.fillDone(); v.testCnt < done {
				if v.testCnt++; v.testCnt == done {
					v.lfsr = lfsrMask
				}
			}
		} else {
			nat[i] = (v.acc + uint32(v.freq)) & accMask
		}
		if rising(v.prev2, v.prev) {
			v.lfsr = lfsrNext(v.lfsr)
		}
		if v.relShift {
			v.relShift = false
			// The feedback taps bit 22 as set while test was held.
			v.lfsr = v.lfsr<<1&lfsrMask | (v.lfsr>>17&1 ^ 1)
		}
	}
	for i, src := 0, 2; i < 3; i, src = i+1, i { // voice 1 syncs from 3, 2 from 1, 3 from 2
		v := &c.v[i]
		acc := nat[i]
		// The reset comes one clock after the source MSB rose.
		if v.ctrl&ctrlSync != 0 && prev1[src]&accMSB == 0 && prev[src]&accMSB != 0 {
			acc = 0 // the clock then adds the step to the cleared value
			if v.ctrl&ctrlTest == 0 {
				acc = uint32(v.freq)
			}
		}
		v.acc = acc
		v.clockOutputs(c.model, prev[i], prev[src])
	}
	pull := c.msbPull()
	for i := range c.v {
		v := &c.v[i]
		var out uint16
		sel := v.ctrl >> 4
		doPull := pull && sel&SelSawtooth != 0 && sel&^SelSawtooth != 0
		if sel&SelNoise != 0 && sel&^SelNoise != 0 {
			if c.fitted {
				// The output is sampled before the register is pulled
				// down, which happens at the next cycle.
				out = c.wave(i, false)
				v.pullOut, v.pullPend = out, true
				c.pend = true
				if c.model == Model8580 {
					v.pullOut = c.waveAhead(i)
				}
			} else {
				out = c.wave(i, true)
			}
		} else if doPull {
			out = c.wave(i, false)
		}
		if doPull && out&0x800 == 0 && v.acc&accMSB != 0 {
			v.msbClr = true
			c.pend = true
		}
		if v.env.npend != 0 {
			v.env.clockWrites()
		}
		v.env.step()
	}
}

// flushPending applies the write-backs of the last cycle, which happen at
// the start of the next cycle: the clear of the accumulator MSB and, with the
// fitted combiner, the pull-down of the noise register by the output.
func (c *Chip) flushPending() {
	if !c.pend {
		return
	}
	c.pend = false
	for i := range c.v {
		v := &c.v[i]
		if v.msbClr {
			v.acc &^= accMSB
			v.msbClr = false
		}
		if v.pullPend {
			v.lfsr = pullLow(v.lfsr, v.pullOut)
			v.pullPend = false
		}
	}
}

// msbPull reports whether the 6581 oscillator MSB write-back applies to the
// chip: it belongs to the fitted combiner.
func (c *Chip) msbPull() bool { return c.fitted && c.model == Model6581 }

// bulk advances k cycles in which no sync edge happens and no voice needs
// the per-cycle noise write-back.
func (c *Chip) bulk(k uint64) {
	if k == 0 {
		return
	}
	statBulk(k)
	c.flushPending()
	c.bulkOsc(k)
	for i := range c.v {
		c.v[i].env.skipWrites(k)
		c.v[i].env.advance(k)
	}
}

// bulkOsc is bulk without the envelopes. It leaves the noise register of a
// voice with a combined noise waveform alone: [Chip.genWave] steps it.
func (c *Chip) bulkOsc(k uint64) {
	var before, step [3]uint32
	for i := range c.v {
		v := &c.v[i]
		before[i] = v.acc
		step[i] = v.accFreq()
		if !v.noiseCombined() {
			// The register shifts two clocks after the clock bit rises: the
			// edges of the two clocks before the run, then those inside it.
			n := uint64(0)
			if rising(v.prev2, v.prev) {
				n++
			}
			if k >= 2 && rising(v.prev, v.acc) {
				n++
			}
			if k > 2 && step[i] != 0 {
				n += crossCount(v.acc, step[i], k-2, noiseClk)
			}
			v.lfsr = lfsrAdvance(v.lfsr, n)
		}
		if v.ctrl&ctrlTest != 0 {
			if done := uint64(c.par.fillDone()); uint64(v.testCnt) < done {
				if uint64(v.testCnt)+k >= done {
					v.testCnt = uint32(done)
					v.lfsr = lfsrMask
				} else {
					v.testCnt += uint32(k)
				}
			}
		} else if v.freq != 0 {
			before[i] = uint32((uint64(v.acc) + (k-1)*uint64(v.freq)) & accMask)
			v.acc = uint32((uint64(v.acc) + k*uint64(v.freq)) & accMask)
		}
	}
	for i, ring := 0, 2; i < 3; i, ring = i+1, i {
		v := &c.v[i]
		sel := v.ctrl >> 4
		b := before[i]
		if k == 1 {
			v.prev2 = v.prev
		} else {
			v.prev2 = (b - step[i]) & accMask
		}
		v.prev = b
		if v.ctrl&ctrlTest != 0 || uint16(b>>12) >= v.pw {
			v.pulseReg = 0xfff
		} else {
			v.pulseReg = 0
		}
		v.pwSnap = v.pw
		if c.model == Model8580 {
			v.loadRegs(b, before[ring])
		}
		v.lastCtrl = v.ctrl
		if sel == 0 && v.holdVal != 0 {
			v.holdAge = uint32(min(uint64(v.holdAge)+k, uint64(c.par.holdEnd())))
			v.holdDone(c.model)
		}
	}
}

// horizon returns the number of cycles up to and including the next cycle
// that needs a full step: a sync edge or a noise write-back. It is
// maxEventTime when there is none.
func (c *Chip) horizon() uint64 {
	if c.anyNoiseCombined() {
		statCut(hrNoiseCombined)
		return 1
	}
	return c.runHorizon()
}

// runHorizon is horizon without the noise write-back, which the block
// generator handles itself. It is the minimum of the next sync event,
// envelope event and MSB write-back event of the three voices. The
// conditions are, per voice:
//
//   - an envelope write due, or a rate counter match that does nothing;
//   - the first clock after a change that takes the registered path;
//   - a refill of the noise register under test, the release of test;
//   - a rising source MSB for sync, or the cycle that raises it;
//   - with the MSB write-back, a pending clear, a set MSB, or the cycle that
//     sets it.
func (c *Chip) runHorizon() uint64 {
	h := uint64(maxEventTime)
	why := hrNone
	msb := c.msbPull()
	fill := c.par.fillDone()
	for i, src := 0, 2; i < 3; i, src = i+1, i {
		v := &c.v[i]
		s := &c.v[src]
		if v.env.npend != 0 {
			if t := v.env.pending(); t < h {
				h = t
				why = hrEnvPending
			}
		}
		if v.env.skip {
			if t := v.env.toTick(); t < h {
				h = t // the match that does nothing takes a full step
				why = hrEnvSkip
			}
		}
		if v.relShift {
			statCut(hrRelShift)
			return 1
		}
		test := v.ctrl&ctrlTest != 0
		if test && v.ctrl&(SelNoise<<4) != 0 && v.testCnt < fill {
			statCut(hrTestNoiseFill)
			return 1 // the noise output changes while the register refills
		}
		if (v.lastCtrl^v.ctrl)&(0xf0|ctrlRing) != 0 || v.pwSnap != v.pw || (test && v.acc != 0) {
			statCut(hrRegistered)
			return 1 // the first clock after a change takes the registered path
		}
		if v.ctrl&ctrlSync != 0 {
			if s.prev&accMSB == 0 && s.acc&accMSB != 0 {
				statCut(hrSyncRose)
				return 1 // the source MSB rose in the last clock
			}
			if !test && s.ctrl&ctrlTest == 0 && s.freq != 0 {
				if t := crossIn(s.acc, uint32(s.freq), 23) + 1; t < h {
					h = t
					why = hrSyncCross
				}
			}
		}
		if msb && v.msbPull() {
			switch {
			case v.msbClr || v.acc&accMSB != 0:
				statCut(hrMSBPending)
				return 1
			case !test && v.freq != 0:
				if t := crossIn(v.acc, uint32(v.freq), 23); t < h {
					h, why = t, hrMSBCross
				}
			}
		}
	}
	statCut(why)
	return h
}

// jump advances n cycles, equal to n calls of step.
func (c *Chip) jump(n uint64) {
	for n > 0 {
		h := c.horizon()
		if h > n {
			c.bulk(n)
			return
		}
		statCount()
		c.bulk(h - 1)
		statStep()
		c.step()
		n -= h
	}
}

// NextEvent catches up to cycle and returns the first later cycle at which
// a discrete state changes if no register is written: a noise register
// clock, a sync reset, the test refill, a combined-noise write-back or an
// envelope tick that changes a level. The returned cycle is the one at
// which a read sees the change. It is math.MaxUint64 when nothing will
// change. Use it to bound how far a caller can skip.
func (c *Chip) NextEvent(cycle uint64) uint64 {
	c.advance(cycle)
	h := c.horizon()
	for i := range c.v {
		v := &c.v[i]
		if rising(v.prev2, v.prev) {
			h = 1
		} else if rising(v.prev, v.acc) {
			h = min(h, 2)
		}
		if v.ctrl&ctrlTest != 0 {
			if t := c.par.nextFill(v.testCnt); t != 0 {
				h = min(h, uint64(t))
			}
		} else if v.freq != 0 {
			if t := crossIn(v.acc, uint32(v.freq), noiseClk) + 2; t < h {
				h = t
			}
		}
		if v.env.decNext {
			h = 1
		} else if !v.env.frozen() {
			if t := v.env.toTick(); t < h {
				h = t
			}
		}
	}
	if h == maxEventTime {
		return maxEventTime
	}
	return c.now + h
}

// waveAhead is the output of voice i computed from the accumulator as it is
// now, one clock ahead of the registered output of the 8580.
func (c *Chip) waveAhead(i int) uint16 {
	v := &c.v[i]
	sel := v.lastCtrl >> 4
	var w Waves
	if sel&SelTriangle != 0 {
		w.Triangle = triangle(v.acc, ringIn(c.v[(i+2)%3].acc, v.lastCtrl))
	}
	if sel&SelSawtooth != 0 {
		w.Sawtooth = uint16(v.acc >> 12)
	}
	if sel&SelPulse != 0 && (v.ctrl&ctrlTest != 0 || uint16(v.acc>>12) >= v.pw) {
		w.Pulse = 0xfff
	}
	w.Noise = noiseOut(c.lfsrNow(v))
	return c.combine(c.model, sel, w) & 0xfff
}

// anyNoiseCombined reports whether a voice has a combined noise waveform.
func (c *Chip) anyNoiseCombined() bool {
	return c.v[0].noiseCombined() || c.v[1].noiseCombined() || c.v[2].noiseCombined()
}
