package synth

import "math"

// wtMaxLFO is the number of Region.LFOs a voice runs; later ones read 0.
const wtMaxLFO = 16

// wtMaxLFOHz bounds the frequency of a region LFO after modulation.
const wtMaxLFOHz = 1000

// wtLFOs is the state of the Region.LFOs of one voice. A voice has it only
// when a modulator reads an LFO or modulates its frequency, so a region
// without them costs nothing.
//
// Each control tick, step first adds the frequency modulators (which read
// the LFO values of the previous tick, so that LFOs can modulate each
// other), then advances every LFO to the tick time. The modulators summed
// after that read the new values. The phase is integrated over time, so a
// frequency that changes does not make the LFO jump.
type wtLFOs struct {
	n   int
	def []RegionLFO
	// cur is the committed state at the previous tick, nxt the state that
	// the latest step computed. val and nval are their outputs.
	cur, nxt   [wtMaxLFO]wtLFOGen
	val, nval  [wtMaxLFO]float64
	rd         *[wtMaxLFO]float64 // the values that sources read.
	fm         []*Modulator       // modulators of ModDestLFOFrequency.
	t          float64            // age of the tick being evaluated.
	hasSampler bool
}

// wtLFOGen is the running state of one LFO.
type wtLFOGen struct {
	t, ph float64 // age and phase (cycles) at the last step.
	cyc   int64   // half cycles run, for sample and hold.
	held  float64
	rng   uint64
}

// lfoBank returns the LFO state of the voice, creating it, or nil when the
// region has no LFOs.
func (w *wtMods) lfoBank(r *Region) *wtLFOs {
	if w.lfos == nil && len(r.LFOs) > 0 {
		b := &wtLFOs{n: min(len(r.LFOs), wtMaxLFO), def: r.LFOs}
		b.rd = &b.val
		for i := 0; i < b.n; i++ {
			b.cur[i].ph = wtWrap(r.LFOs[i].Phase)
			b.hasSampler = b.hasSampler || r.LFOs[i].Wave == LFOSampleHold
		}
		w.lfos = b
	}
	return w.lfos
}

// addLFOFreq registers a ModDestLFOFrequency modulator.
func (w *wtMods) addLFOFreq(r *Region, m *Modulator) {
	if b := w.lfoBank(r); b != nil {
		b.fm = append(b.fm, m)
	}
}

// seedLFOs seeds the sample and hold generators from the note's stamp, an
// engine counter, so that renders repeat. It draws the first held values.
func (w *wtMods) seedLFOs(stamp uint64) {
	if w == nil || w.lfos == nil || !w.lfos.hasSampler {
		return
	}
	b := w.lfos
	for i := 0; i < b.n; i++ {
		g := &b.cur[i]
		g.rng = (stamp+1)*0x9e3779b97f4a7c15 ^ uint64(i+1)*0xbf58476d1ce4e5b9 ^ wtRandSeed
		if g.rng == 0 {
			g.rng = 1
		}
		if b.def[i].Wave == LFOSampleHold {
			g.held = g.draw()
		}
	}
}

// draw returns the next number from -1 to 1 of the generator.
func (g *wtLFOGen) draw() float64 {
	x := g.rng
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	g.rng = x
	return 2*float64((x*0x2545f4914f6cdd1d)>>11)/(1<<53) - 1
}

func wtWrap(p float64) float64 {
	if math.IsNaN(p) || math.IsInf(p, 0) {
		return 0
	}
	return p - math.Floor(p)
}

// step advances the LFOs to age b.t and leaves their values in b.rd.
func (b *wtLFOs) step(w *wtMods, v *wtVoice, p *channelParams) {
	var add [wtMaxLFO]float64
	b.rd = &b.val
	for _, m := range b.fm {
		add[m.DestIndex] += w.output(m, v, p)
	}
	for i := 0; i < b.n; i++ {
		b.nxt[i] = b.cur[i]
		b.nval[i] = b.nxt[i].step(&b.def[i], b.def[i].Frequency+add[i], b.t)
	}
	b.rd = &b.nval
}

// commit makes the state of the latest step the current one.
func (b *wtLFOs) commit() {
	b.cur, b.val = b.nxt, b.nval
}

// step moves the LFO to age t at frequency f and returns its output.
func (g *wtLFOGen) step(l *RegionLFO, f, t float64) float64 {
	if !(f > 0) {
		f = 0
	}
	f = math.Min(f, wtMaxLFOHz)
	delay := math.Max(l.Delay, 0)
	g.ph += f * (math.Max(t, delay) - math.Max(g.t, delay))
	g.t = t
	if t < delay {
		return 0
	}
	if l.Wave == LFOSampleHold {
		// sfzformat.com: a new random value twice per period.
		c := int64(math.Floor(2 * g.ph))
		for n := 0; g.cyc < c && n < 8; n++ {
			g.held = g.draw()
			g.cyc++
		}
		g.cyc = max(g.cyc, c)
	}
	out := wtLFOWave(l.Wave, g.ph-math.Floor(g.ph), g.held)
	if l.Fade > 0 {
		out *= math.Min((t-delay)/l.Fade, 1)
	}
	return out
}

// wtLFOWave is the waveform at phase p (0 to 1 of a cycle). The pulses and
// the square are unipolar, 1 then 0 (tag W: sforzando 1.982, sfizz and
// liquidsfz renders swing between the full depth and none; sforzando swings
// lfo1_volume=6 on volume=-12 between -6 and -12 dB with lfoN_wave 2 to 5).
func wtLFOWave(w LFOWave, p, held float64) float64 {
	pulse := func(duty float64) float64 {
		if p < duty {
			return 1
		}
		return 0
	}
	switch w {
	case LFOTriangle:
		return trianglePhase(p)
	case LFOSine:
		return math.Sin(2 * math.Pi * p)
	case LFOPulse75:
		return pulse(0.75)
	case LFOSquare:
		return pulse(0.5)
	case LFOPulse25:
		return pulse(0.25)
	case LFOPulse12:
		return pulse(0.125)
	case LFORampUp:
		return 2*p - 1
	case LFORampDown:
		return 1 - 2*p
	case LFOSampleHold:
		return held
	}
	return 0
}

// source is the output of LFO i for a modulator input, 0 before the voice
// has run or past the last LFO.
func (b *wtLFOs) source(i uint8) float64 {
	if int(i) >= b.n {
		return 0
	}
	return b.rd[i]
}
