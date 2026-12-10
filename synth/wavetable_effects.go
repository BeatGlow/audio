package synth

import "math"

// The send effects of the wavetable engine: a plate reverb and a chorus,
// both mono in and stereo out. Voices write into a mono reverb bus and a
// mono chorus bus, scaled by their send; after the voices are mixed the
// engine runs the buses through the effects and adds the stereo returns to
// the dry mix.
//
// References:
//   - Jon Dattorro, "Effect Design Part 1: Reverberator and Other Filters",
//     J. Audio Eng. Soc. 45(9), 1997: the plate reverberator.
//   - Jon Dattorro, "Effect Design Part 2: Delay-Line Modulation and
//     Chorus", J. Audio Eng. Soc. 45(10), 1997: the chorus.
const (
	// wtSendPerCC is the send added at CC 91 or CC 93 of 127: the SoundFont
	// 2.04 default modulators 8.4.8 and 8.4.9, amount 200 in 0.1% units.
	wtSendPerCC = 0.2

	// wtFXQuiet is how long in seconds the effect output must stay below wtFXFloor, with no voice sending, before the effects
	// are switched off. It is longer than the longest loop of the tank
	// delays (0.4 s), so a gap between echoes cannot end the tail early.
	wtFXQuiet = 1.0
	// wtFXFloor is the output peak, -120 dB, below which the effects count
	// as silent.
	wtFXFloor = 1e-6

	// wtReverbRate is the sample rate of the delay lengths in Dattorro's
	// plate (29761 Hz); the lengths are scaled to the engine rate.
	wtReverbRate = 29761.0
	// wtReverbDecay is the feedback gain of each tank half; Dattorro's
	// own setting for the plate is 0.5 too. The two halves make a loop of
	// 0.73 s that loses 12 dB per round, and with the damping below the
	// measured level of an impulse falls about 33 dB per second: a reverb
	// time of about 2 s, a medium room to small hall.
	wtReverbDecay = 0.5
	// wtReverbDamping is the pole of the one-pole lowpass in each tank
	// half, y = (1-d)*x + d*y. 0.35 gives about -3 dB at 7 kHz per pass
	// at 44.1 kHz, so the highs die faster than the lows, as in a room
	// with soft walls.
	wtReverbDamping = 0.35
	// wtReverbBandwidth is the coefficient of the input lowpass,
	// y = b*x + (1-b)*y (Dattorro's "bandwidth"). 0.9 takes the very top off.
	wtReverbBandwidth = 0.9
	// wtReverbReturn scales the summed output taps (Dattorro scales each
	// by 0.6). Measured with white noise at a send of 1, the return comes
	// back at -0.6 dB of the level that went in, per channel.
	wtReverbReturn = 0.6
	// wtReverbExcursion is the peak modulation of the tank allpass delays
	// in samples at wtReverbRate; the LFOs run near 1 Hz.
	wtReverbExcursion = 8.0

	// Chorus: two taps per side, 11 and 17 ms centers with a depth of
	// 3 ms, so the delay sweeps 8 to 20 ms. The slow sine LFOs of the two
	// taps differ in rate, and the right side runs a quarter cycle ahead
	// of the left, which decorrelates the channels.
	wtChorusDelay1, wtChorusDelay2 = 0.011, 0.017 // seconds.
	wtChorusDepth                  = 0.003        // seconds.
	wtChorusHz1, wtChorusHz2       = 0.55, 0.83
	wtChorusReturn                 = 1.0
)

// wtSends returns the reverb and chorus send of a voice, 0 to 1: the region
// send plus the channel controllers CC 91 and CC 93 through the SoundFont
// 2.04 default modulators 8.4.8 and 8.4.9.
func wtSends(r *Region, p *channelParams, reverbMod, chorusMod float64) (reverb, chorus float64) {
	reverb = r.ReverbSend + reverbMod + wtSendPerCC*float64(p.reverb)/127
	chorus = r.ChorusSend + chorusMod + wtSendPerCC*float64(p.chorus)/127
	return min(max(reverb, 0), 1), min(max(chorus, 0), 1)
}

// fxLine is a delay line in a ring buffer of a power of two.
type fxLine struct {
	buf  []float32
	mask int
	w    int
}

func newFXLine(maxDelay int) fxLine {
	n := 1
	for n < maxDelay+2 {
		n <<= 1
	}
	return fxLine{buf: make([]float32, n), mask: n - 1}
}

func (l *fxLine) push(x float32) {
	l.w = (l.w + 1) & l.mask
	l.buf[l.w] = x
}

// tap returns the sample written d+1 pushes ago.
func (l *fxLine) tap(d int) float32 { return l.buf[(l.w-d)&l.mask] }

// tapFrac reads d+1 pushes ago, d fractional, with linear interpolation.
func (l *fxLine) tapFrac(d float32) float32 {
	i := int(d)
	f := d - float32(i)
	a := l.buf[(l.w-i)&l.mask]
	b := l.buf[(l.w-i-1)&l.mask]
	return a + f*(b-a)
}

func (l *fxLine) clear() { clear(l.buf); l.w = 0 }

// fxAllpass is a Schroeder allpass of delay samples with gain g, in the
// form of Dattorro's figures: w = x + g*z, y = z - g*w, with z the delay
// output. mod is the modulation excursion in samples; zero means a fixed
// delay.
type fxAllpass struct {
	line  fxLine
	delay int
	g     float32
}

func newFXAllpass(delay, mod int, g float32) fxAllpass {
	return fxAllpass{line: newFXLine(delay + mod + 2), delay: delay, g: g}
}

func (a *fxAllpass) process(x float32) float32 {
	z := a.line.tap(a.delay - 1)
	w := x + a.g*z
	a.line.push(w)
	return z - a.g*w
}

// processBlock runs buf through the allpass in place.
func (a *fxAllpass) processBlock(buf []float32) {
	l := &a.line
	b, mask, w := l.buf, l.mask, l.w
	g, k := a.g, a.delay-1
	for i, x := range buf {
		z := b[(w-k)&mask]
		v := x + g*z
		w = (w + 1) & mask
		b[w] = v
		buf[i] = z - g*v
	}
	l.w = w
}

// processMod is process with the read position moved by m samples.
func (a *fxAllpass) processMod(x, m float32) float32 {
	z := a.line.tapFrac(float32(a.delay-1) + m)
	w := x + a.g*z
	a.line.push(w)
	return z - a.g*w
}

// fxDelay is a plain delay of a fixed length.
type fxDelay struct {
	line  fxLine
	delay int
}

func newFXDelay(delay int) fxDelay { return fxDelay{line: newFXLine(delay + 2), delay: delay} }

func (d *fxDelay) out() float32   { return d.line.tap(d.delay - 1) }
func (d *fxDelay) push(x float32) { d.line.push(x) }

// fxHalf is one half of the tank: a modulated allpass, a delay, a damping
// lowpass, a decay gain, an allpass and a delay.
type fxHalf struct {
	ap1  fxAllpass
	del1 fxDelay
	ap2  fxAllpass
	del2 fxDelay
	damp float32 // lowpass state.
	// LFO of the modulated allpass: a rotation, sine and cosine.
	s, c, sw, cw, phase0 float64
}

// fxReverb is Dattorro's plate reverberator (Part 1, figure 1): an input
// bandwidth filter, four input diffusion allpasses, and the figure-8 tank
// of two halves that feed each other, with the stereo output taken from taps
// across the tank.
type fxReverb struct {
	bw    float32
	in    [4]fxAllpass
	l, r  fxHalf
	taps  [2][7]fxTap // output taps per side.
	excur float32
	// block is true when every feedback path of the tank is longer than
	// wtControl frames, so each half can run a whole block on its own.
	block bool
}

// fxTap is one output tap: a line of the tank, the delay in samples and the
// sign.
type fxTap struct {
	line *fxLine
	d    int
	sign float32
}

// scaled converts a delay length of Dattorro's plate to the engine rate.
func scaled(n int, rate float64) int { return max(int(math.Round(float64(n)*rate/wtReverbRate)), 2) }

func newFXReverb(rate float64) *fxReverb {
	s := func(n int) int { return scaled(n, rate) }
	exc := int(math.Ceil(wtReverbExcursion*rate/wtReverbRate)) + 1
	rv := &fxReverb{excur: float32(wtReverbExcursion * rate / wtReverbRate)}
	// Input diffusion: 142, 107 at 0.75 and 379, 277 at 0.625.
	rv.in = [4]fxAllpass{
		newFXAllpass(s(142), 0, 0.75), newFXAllpass(s(107), 0, 0.75),
		newFXAllpass(s(379), 0, 0.625), newFXAllpass(s(277), 0, 0.625),
	}
	// Decay diffusion 1 is 0.7 with the negative sign of the figure,
	// decay diffusion 2 is decay+0.15 limited to 0.25..0.5.
	d2 := float32(min(max(wtReverbDecay+0.15, 0.25), 0.5))
	rv.l = fxHalf{
		ap1: newFXAllpass(s(672), exc, -0.7), del1: newFXDelay(s(4453)),
		ap2: newFXAllpass(s(1800), 0, d2), del2: newFXDelay(s(3720)),
	}
	rv.r = fxHalf{
		ap1: newFXAllpass(s(908), exc, -0.7), del1: newFXDelay(s(4217)),
		ap2: newFXAllpass(s(2656), 0, d2), del2: newFXDelay(s(3163)),
	}
	// The allpass LFOs run at 1.0 and 0.8 Hz, a quarter cycle apart.
	for i, h := range []*fxHalf{&rv.l, &rv.r} {
		hz := 1.0 - 0.2*float64(i)
		h.sw, h.cw = math.Sincos(2 * math.Pi * hz / rate)
		h.phase0 = 0.5 * math.Pi * float64(i)
		h.s, h.c = math.Sincos(h.phase0)
	}
	// Output taps of the paper's table 2, in samples at 29761 Hz.
	rv.taps[0] = [7]fxTap{
		{&rv.r.del1.line, s(266), 1},
		{&rv.r.del1.line, s(2974), 1},
		{&rv.r.ap2.line, s(1913), -1},
		{&rv.r.del2.line, s(1996), 1},
		{&rv.l.del1.line, s(1990), -1},
		{&rv.l.ap2.line, s(187), -1},
		{&rv.l.del2.line, s(1066), -1},
	}
	rv.taps[1] = [7]fxTap{
		{&rv.l.del1.line, s(353), 1},
		{&rv.l.del1.line, s(3627), 1},
		{&rv.l.ap2.line, s(1228), -1},
		{&rv.l.del2.line, s(2673), 1},
		{&rv.r.del1.line, s(2111), -1},
		{&rv.r.ap2.line, s(335), -1},
		{&rv.r.del2.line, s(121), -1},
	}
	// A half reads only samples older than the block, and the other half
	// reads the delay line of this one after it has run, so the delays
	// must exceed the block and the delay lines need that much slack.
	rv.block = true
	for _, h := range []*fxHalf{&rv.l, &rv.r} {
		rv.block = rv.block &&
			h.ap1.delay-1-int(math.Ceil(float64(rv.excur)))-3 >= wtControl &&
			h.del1.delay >= wtControl+2 && h.ap2.delay >= wtControl+1 &&
			h.del2.delay >= wtControl+1 &&
			len(h.del2.line.buf) >= h.del2.delay+2+wtControl
	}
	// Clamp the taps to the line lengths of this rate.
	for i := range rv.taps {
		for j := range rv.taps[i] {
			t := &rv.taps[i][j]
			t.d = min(t.d, len(t.line.buf)-2)
			// A block of taps is read after the lines have run it.
			rv.block = rv.block && t.d+wtControl <= len(t.line.buf)
		}
	}
	return rv
}

func (h *fxHalf) lfo() float32 {
	s, c := h.s*h.cw+h.c*h.sw, h.c*h.cw-h.s*h.sw
	h.s, h.c = s, c
	return float32(s)
}

func (h *fxHalf) clear() {
	h.ap1.line.clear()
	h.del1.line.clear()
	h.ap2.line.clear()
	h.del2.line.clear()
	h.damp = 0
}

func (rv *fxReverb) clear() {
	for i := range rv.in {
		rv.in[i].line.clear()
	}
	rv.l.clear()
	rv.r.clear()
	rv.bw = 0
	rv.l.s, rv.l.c = math.Sincos(rv.l.phase0)
	rv.r.s, rv.r.c = math.Sincos(rv.r.phase0)
}

// process runs in through the plate and adds the stereo return to left and
// right.
func (rv *fxReverb) process(in, left, right []float32) {
	const decay, damp = wtReverbDecay, wtReverbDamping
	// The input stage does not depend on the tank, so it runs a stage at a
	// time over the block.
	var diff [wtControl]float32
	dif := diff[:len(in)]
	bw := rv.bw
	for i, x := range in {
		bw += wtReverbBandwidth * (x - bw)
		dif[i] = bw
	}
	rv.bw = bw
	for k := range rv.in {
		rv.in[k].processBlock(dif)
	}
	if rv.block {
		// Both halves read the other's del2 output as it was before the
		// block.
		lw, rw := rv.l.del2.line.w, rv.r.del2.line.w
		rv.l.runBlock(dif, &rv.r.del2, rw, rv.excur, decay, damp)
		rv.r.runBlock(dif, &rv.l.del2, lw, rv.excur, decay, damp)
		var yl, yr [wtControl]float32
		rv.tapBlock(&rv.taps[0], yl[:len(in)])
		rv.tapBlock(&rv.taps[1], yr[:len(in)])
		for i := range in {
			left[i] += yl[i] * wtReverbReturn
			right[i] += yr[i] * wtReverbReturn
		}
		return
	}
	for i, d := range dif {
		// Cross feedback: each half takes the other's last delay.
		fl := rv.r.del2.out() * decay
		fr := rv.l.del2.out() * decay
		rv.l.step(d+fl, rv.excur, decay, damp)
		rv.r.step(d+fr, rv.excur, decay, damp)
		var yl, yr float32
		for _, t := range rv.taps[0] {
			yl += t.sign * t.line.tap(t.d)
		}
		for _, t := range rv.taps[1] {
			yr += t.sign * t.line.tap(t.d)
		}
		left[i] += yl * wtReverbReturn
		right[i] += yr * wtReverbReturn
	}
}

// tapBlock sets y to the sum of the taps for each frame of the block just
// run through the tank. The lines hold the whole block: the taps are
// checked against that when the reverb is built.
func (rv *fxReverb) tapBlock(taps *[7]fxTap, y []float32) {
	n := len(y)
	for _, t := range taps {
		b, mask := t.line.buf, t.line.mask
		// The frame i of the block was written at w-(n-1-i).
		p := t.line.w - (n - 1) - t.d
		sign := t.sign
		for i := range y {
			y[i] += sign * b[(p+i)&mask]
		}
	}
}

// runBlock runs the block through this half, with the delay line of the
// other half's last stage as the cross feedback; ow is the write position
// of that line before the block. Every read is of a sample older than
// the block, which the delays checked in newFXReverb guarantee, so the
// stages can run frame by frame in one loop.
func (h *fxHalf) runBlock(in []float32, other *fxDelay, ow int, excur, decay, damp float32) {
	a1, d1, a2, d2 := &h.ap1, &h.del1, &h.ap2, &h.del2
	bd1, md1, wd1 := d1.line.buf, d1.line.mask, d1.line.w
	b2, m2, w2 := a2.line.buf, a2.line.mask, a2.line.w
	bd2, md2, wd2 := d2.line.buf, d2.line.mask, d2.line.w
	ob, om, od := other.line.buf, other.line.mask, other.delay-1
	g2 := a2.g
	k2, kd1 := a2.delay-1, d1.delay-1
	hd := h.damp
	s, c, sw, cw := h.s, h.c, h.sw, h.cw
	for i, d := range in {
		fl := ob[(ow+i-od)&om] * decay
		x := d + fl
		s, c = s*cw+c*sw, c*cw-s*sw
		m := excur * float32(s)
		aa := a1.processMod(x, m)
		wd1 = (wd1 + 1) & md1
		bd1[wd1] = aa
		dv := bd1[(wd1-kd1)&md1]
		hd = (1-damp)*dv + damp*hd
		z2 := b2[(w2-k2)&m2]
		w := hd*decay + g2*z2
		w2 = (w2 + 1) & m2
		b2[w2] = w
		wd2 = (wd2 + 1) & md2
		bd2[wd2] = z2 - g2*w
	}
	d1.line.w, a2.line.w, d2.line.w = wd1, w2, wd2
	h.damp = hd
	h.s, h.c = s, c
}

// step runs one sample through a tank half.
func (h *fxHalf) step(x, excur, decay, damp float32) {
	a := h.ap1.processMod(x, excur*h.lfo())
	h.del1.push(a)
	d := h.del1.out()
	h.damp = (1-damp)*d + damp*h.damp
	b := h.ap2.process(h.damp * decay)
	h.del2.push(b)
}

// fxChorus is a chorus after Dattorro's Part 2: modulated delay taps read
// with linear interpolation, no feedback.
type fxChorus struct {
	line         fxLine
	rate         float64
	base1, base2 float32 // center delays in samples.
	depth        float32
	// Two sine LFOs as rotations: sin and cos of each give the phases
	// 0 and a quarter cycle for the two sides, and the negatives give a half
	// cycle more.
	s1, c1, s2, c2 float64
	sw1, cw1       float64
	sw2, cw2       float64
}

func newFXChorus(rate float64) *fxChorus {
	n := int((wtChorusDelay2+wtChorusDepth)*rate) + 4
	c := &fxChorus{
		line:  newFXLine(n),
		rate:  rate,
		base1: float32(wtChorusDelay1 * rate), base2: float32(wtChorusDelay2 * rate),
		depth: float32(wtChorusDepth * rate),
	}
	c.sw1, c.cw1 = math.Sincos(2 * math.Pi * wtChorusHz1 / rate)
	c.sw2, c.cw2 = math.Sincos(2 * math.Pi * wtChorusHz2 / rate)
	c.reset()
	return c
}

func (c *fxChorus) reset() {
	c.line.clear()
	c.s1, c.c1, c.s2, c.c2 = 0, 1, 0, 1
}

// process delays in and adds the stereo return to left and right.
func (c *fxChorus) process(in, left, right []float32) {
	buf, mask, w := c.line.buf, c.line.mask, c.line.w
	s1, c1, s2, c2 := c.s1, c.c1, c.s2, c.c2
	sw1, cw1, sw2, cw2 := c.sw1, c.cw1, c.sw2, c.cw2
	base1, base2, depth := c.base1, c.base2, c.depth
	tap := func(w int, d float32) float32 {
		i := int(d)
		f := d - float32(i)
		a := buf[(w-i)&mask]
		b := buf[(w-i-1)&mask]
		return a + f*(b-a)
	}
	for i, x := range in {
		w = (w + 1) & mask
		buf[w] = x
		fs1, fc1, fs2, fc2 := float32(s1), float32(c1), float32(s2), float32(c2)
		yl := tap(w, base1+depth*fs1) + tap(w, base2-depth*fs2)
		yr := tap(w, base1+depth*fc1) + tap(w, base2-depth*fc2)
		left[i] += yl * (0.5 * wtChorusReturn)
		right[i] += yr * (0.5 * wtChorusReturn)
		s1, c1 = s1*cw1+c1*sw1, c1*cw1-s1*sw1
		s2, c2 = s2*cw2+c2*sw2, c2*cw2-s2*sw2
	}
	c.line.w = w
	c.s1, c.c1, c.s2, c.c2 = s1, c1, s2, c2
	// Keep the rotations on the unit circle.
	n1, n2 := math.Hypot(c.s1, c.c1), math.Hypot(c.s2, c.c2)
	c.s1, c.c1, c.s2, c.c2 = c.s1/n1, c.c1/n1, c.s2/n2, c.c2/n2
}

// wtEffects holds the buses and effects of one engine. The buffers are
// allocated once.
type wtEffects struct {
	revBus, choBus [wtControl]float32
	reverb         *fxReverb
	chorus         *fxChorus
	on             bool  // the effects are running, with voices sending or a tail left.
	quiet          int64 // frames the output has been below wtFXFloor with no input.
	quietMax       int64
}

func newWTEffects(rate float64) *wtEffects {
	return &wtEffects{
		reverb:   newFXReverb(rate),
		chorus:   newFXChorus(rate),
		quietMax: int64(wtFXQuiet * rate),
	}
}

func (f *wtEffects) reset() {
	f.reverb.clear()
	f.chorus.reset()
	f.on, f.quiet = false, 0
}

// clearBuses zeroes the first n frames of the buses.
func (f *wtEffects) clearBuses(n int) {
	clear(f.revBus[:n])
	clear(f.choBus[:n])
}

// run processes the first len(left) frames of the buses into left and
// right. sending is true when a voice wrote to the buses in this period.
func (f *wtEffects) run(left, right []float32, sending bool) {
	n := len(left)
	var wl, wr [wtControl]float32
	f.reverb.process(f.revBus[:n], wl[:n], wr[:n])
	f.chorus.process(f.choBus[:n], wl[:n], wr[:n])
	var peak float32
	for i := range n {
		left[i] += wl[i]
		right[i] += wr[i]
		peak = max(peak, abs32(wl[i]), abs32(wr[i]))
	}
	f.on = true
	if sending || peak >= wtFXFloor {
		f.quiet = 0
		return
	}
	f.quiet += int64(n)
	if f.quiet >= f.quietMax {
		f.reset()
	}
}

func abs32(x float32) float32 { return float32(math.Abs(float64(x))) }
