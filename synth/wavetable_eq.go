package synth

import "math"

// wtMaxEQ is the number of Region.EQ bands a voice runs; later ones are
// ignored.
const wtMaxEQ = 8

// Limits of a band after modulation: the SFZ ranges of eqN_bw (0.001 to 4
// octaves) and eqN_gain (-96 to 24 dB), and a frequency from 10 Hz to 0.45
// of the rate.
const (
	wtEQMinHz   = 10
	wtEQMinBW   = 0.001
	wtEQMaxBW   = 4
	wtEQMinGain = -96
	wtEQMaxGain = 24
)

// wtEQDest reports whether d is one of the equalizer destinations.
func wtEQDest(d ModDest) bool { return d >= ModDestEQFrequency && d <= ModDestEQGain }

// wtEQBand is the running state of one peaking band.
type wtEQBand struct {
	ri       int        // index in Region.EQ.
	base     [3]float64 // frequency, bandwidth and gain with the static modulators.
	dyn      bool       // a modulator moves the band at control ticks.
	last     [3]float64 // the values that tgt was designed for.
	designed bool

	coef, dcoef, tgt [5]float64 // b0, b1, b2, a1, a2 (a0 is 1): now, ramp, target.
	z1, z2           float64
}

// wtEQ is the equalizer chain of one voice: the bands that can change the
// signal, in order. A voice has it only when at least one band does, so a
// region without EQ costs nothing.
type wtEQ struct {
	n    int
	rate float64
	b    [wtMaxEQ]wtEQBand
}

// newWtEQ returns the chain of r for a voice at rate Hz, or nil when no band
// has an effect. w, which may be nil, supplies the modulators of the bands:
// the static ones are added to the base values here, and a band whose gain a
// control tick modulator moves is kept even when its gain is 0.
func newWtEQ(r *Region, w *wtMods, rate float64) *wtEQ {
	if len(r.EQ) == 0 {
		return nil
	}
	e := &wtEQ{rate: rate}
	for i := 0; i < min(len(r.EQ), wtMaxEQ); i++ {
		var st [3]float64
		var dynGain, dyn bool
		if w != nil {
			st, dynGain, dyn = w.eqStatic[i], w.eqDynGain[i], w.eqDyn[i]
		}
		def := r.EQ[i]
		if def.Gain+st[2] == 0 && !dynGain {
			continue
		}
		e.b[e.n] = wtEQBand{
			ri:   i,
			base: [3]float64{def.Frequency + st[0], def.Bandwidth + st[1], def.Gain + st[2]},
			dyn:  dyn || dynGain,
		}
		e.n++
	}
	if e.n == 0 {
		return nil
	}
	return e
}

// eqBandCoef returns the biquad coefficients b0, b1, b2, a1 and a2 (a0
// normalized to 1) of a peaking band at hz with gain dB and a bandwidth of bw
// octaves, from the Audio EQ Cookbook by Robert Bristow-Johnson
// (peakingEQ, with BW in octaves):
//
//	A     = 10^(dB/40)
//	w0    = 2 pi f0 / Fs
//	alpha = sin(w0) sinh(ln(2)/2 * BW * w0/sin(w0))
//	b0 = 1 + alpha A, b1 = -2 cos(w0), b2 = 1 - alpha A
//	a0 = 1 + alpha/A, a1 = -2 cos(w0), a2 = 1 - alpha/A
func eqBandCoef(hz, bw, gain, rate float64) [5]float64 {
	hz = math.Min(math.Max(hz, wtEQMinHz), 0.45*rate)
	bw = math.Min(math.Max(bw, wtEQMinBW), wtEQMaxBW)
	gain = math.Min(math.Max(gain, wtEQMinGain), wtEQMaxGain)
	a := math.Pow(10, gain/40)
	w0 := 2 * math.Pi * hz / rate
	sin, cos := math.Sincos(w0)
	alpha := sin * math.Sinh(math.Ln2/2*bw*w0/sin)
	a0 := 1 + alpha/a
	return [5]float64{(1 + alpha*a) / a0, -2 * cos / a0, (1 - alpha*a) / a0, -2 * cos / a0, (1 - alpha/a) / a0}
}

// eval designs the targets of the control tick being evaluated from the
// modulator sums in w (nil for a voice without modulators). A band whose
// values did not change keeps its coefficients.
func (e *wtEQ) eval(w *wtMods) {
	for k := 0; k < e.n; k++ {
		b := &e.b[k]
		v := b.base
		if b.dyn && w != nil {
			add := &w.eqSum[b.ri]
			v[0] += add[0]
			v[1] += add[1]
			v[2] += add[2]
		}
		if !b.designed || v != b.last {
			b.tgt = eqBandCoef(v[0], v[1], v[2], e.rate)
			b.last, b.designed = v, true
		}
	}
}

// start makes the targets of the first evaluation the coefficients the voice
// begins with.
func (e *wtEQ) start() {
	for k := 0; k < e.n; k++ {
		e.b[k].coef = e.b[k].tgt
		e.b[k].dcoef = [5]float64{}
	}
}

// setTargets ramps the coefficients to the targets over a control period.
func (e *wtEQ) setTargets() {
	const inv = 1.0 / wtControl
	for k := 0; k < e.n; k++ {
		b := &e.b[k]
		for i := range b.coef {
			b.dcoef[i] = (b.tgt[i] - b.coef[i]) * inv
		}
	}
}

// process filters out in place through the bands, in order.
func (e *wtEQ) process(out []float32) {
	for k := 0; k < e.n; k++ {
		b := &e.b[k]
		c0, c1, c2, c3, c4 := b.coef[0], b.coef[1], b.coef[2], b.coef[3], b.coef[4]
		d0, d1, d2, d3, d4 := b.dcoef[0], b.dcoef[1], b.dcoef[2], b.dcoef[3], b.dcoef[4]
		z1, z2 := b.z1, b.z2
		for i, s := range out {
			x := float64(s)
			y := c0*x + z1
			z1 = c1*x - c3*y + z2
			z2 = c2*x - c4*y
			out[i] = float32(y)
			c0 += d0
			c1 += d1
			c2 += d2
			c3 += d3
			c4 += d4
		}
		b.coef = [5]float64{c0, c1, c2, c3, c4}
		b.z1, b.z2 = z1, z2
	}
}

// renderEQ is render for a voice with an equalizer: the interpolated sample
// goes through the filter and the bands, then the gains and sends. It runs
// in blocks of at most wtControl frames, as renderPair does.
func (v *wtVoice) renderEQ(left, right, rev, cho []float32) bool {
	var buf [wtControl]float32
	for off := 0; off < len(left); off += wtControl {
		m := min(len(left)-off, wtControl)
		n := v.gen(buf[:m])
		if v.filtering {
			v.filters(buf[:n])
		}
		v.eq.process(buf[:n])
		var rv, ch []float32
		if v.sending() {
			rv, ch = rev[off:], cho[off:]
		}
		v.mix(buf[:n], left[off:], right[off:], rv, ch)
		if n < m {
			return false
		}
	}
	return true
}

// addEQ registers a modulator of an equalizer band: one that reads only the
// velocity and key goes to the static sums, the others are summed at every
// control tick.
func (w *wtMods) addEQ(m *Modulator) {
	k := int(m.Dest - ModDestEQFrequency)
	if wtStaticSource(m.Source.Source) && wtStaticSource(m.AmountSource.Source) {
		w.eqStatic[m.DestIndex][k] += w.output(m, nil, nil)
		return
	}
	w.eqMods = append(w.eqMods, m)
	w.eqDyn[m.DestIndex] = true
	w.eqDynGain[m.DestIndex] = w.eqDynGain[m.DestIndex] || k == 2
}

// sumEQ sums the control tick modulators of the bands, after the LFOs have
// stepped.
func (w *wtMods) sumEQ(v *wtVoice, p *channelParams) {
	w.eqSum = [wtMaxEQ][3]float64{}
	for _, m := range w.eqMods {
		w.eqSum[m.DestIndex][m.Dest-ModDestEQFrequency] += w.output(m, v, p)
	}
}
