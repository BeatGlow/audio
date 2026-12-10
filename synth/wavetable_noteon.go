package synth

import "math"

// Note on modulation of the generators of a region (ModDestDelay through
// ModDestEnvelopeShape) and the dynamic amplitude envelope.
//
// The generator destinations are summed once at note on, from the
// controller values of that moment. They never touch the shared Region: the
// voice plays copies of the LFOs and envelopes that a modulator changes,
// and a target that does not exist (an index past the LFOs, envelopes or
// points of the region) is ignored. ModDestDelay is the exception to
// "on the voice": the delay is spent before a voice exists, so the engine
// sums it in delayMod, from the same inputs.
//
// The dynamic amplitude envelope is selected by Region.DynamicVolumeEnvelope
// (and Region.DynamicVolumeRunning for the delay). A modulator of the volume
// envelope times with a controller input is then summed again at every
// control tick, and the volume envelope follows it for the parts that are
// not under way: the release time always, the delay, attack, hold and
// decay times until their stage starts. A stage under way
// keeps its time, as changing it would make the gain jump. The release time
// in use is the one of the latest tick before note off. The sustain level
// keeps its note on value (W: sforzando 1.982, sfizz and liquidsfz hold
// the sustain when the controller moves with ampeg_dynamic=1, over the
// sfzformat.com text), so sustain modulators
// are not registered here.

// wtNoteOn is the note on state a voice keeps for these destinations.
type wtNoteOn struct {
	gen  []wtGenMod
	egOv []*RegionEnvelope // per Region.Envelopes, nil where unchanged.
	amp  *wtAmpDyn
}

// wtGenMod is the sum of one modulator at note on, for a generator.
type wtGenMod struct {
	dest    ModDest
	idx, pt uint8
	value   float64
}

func wtGenDest(d ModDest) bool { return d >= ModDestLFODelay && d <= ModDestEnvelopeShape }

func wtAmpDest(d ModDest) bool { return d >= ModDestVolDelay && d <= ModDestVolRelease }

func (w *wtMods) noteOn() *wtNoteOn {
	if w.ext == nil {
		w.ext = &wtNoteOn{}
	}
	return w.ext
}

// addGen sums the generator modulator m at note on.
func (w *wtMods) addGen(m *Modulator, p *channelParams) {
	v := w.output(m, nil, p)
	if v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	x := w.noteOn()
	x.gen = append(x.gen, wtGenMod{dest: m.Dest, idx: m.DestIndex, pt: m.DestPoint, value: v})
}

// addAmpDyn registers a modulator of the dynamic amplitude envelope, with
// its value at note on.
func (w *wtMods) addAmpDyn(m *Modulator, on float64) {
	x := w.noteOn()
	if x.amp == nil {
		x.amp = &wtAmpDyn{}
	}
	x.amp.mods = append(x.amp.mods, m)
	x.amp.on[m.Dest-ModDestVolDelay] += on
}

// applyGen builds the LFO and envelope copies of the voice from the note on
// sums. It runs after the LFO bank exists and before the envelopes start.
func (w *wtMods) applyGen(r *Region) {
	x := w.ext
	if x == nil || len(x.gen) == 0 {
		return
	}
	var lfos []RegionLFO
	for _, g := range x.gen {
		switch g.dest {
		case ModDestLFODelay, ModDestLFOFade, ModDestLFOPhase:
			if w.lfos == nil || int(g.idx) >= w.lfos.n {
				continue
			}
			if lfos == nil {
				lfos = append([]RegionLFO(nil), w.lfos.def...)
			}
			l := &lfos[g.idx]
			switch g.dest {
			case ModDestLFODelay:
				l.Delay += g.value
			case ModDestLFOFade:
				l.Fade += g.value
			default:
				l.Phase += g.value
			}
		case ModDestEnvelopeTime, ModDestEnvelopeLevel, ModDestEnvelopeShape:
			if int(g.idx) >= len(r.Envelopes) || int(g.pt) >= len(r.Envelopes[g.idx].Points) {
				continue
			}
			if x.egOv == nil {
				x.egOv = make([]*RegionEnvelope, len(r.Envelopes))
			}
			e := x.egOv[g.idx]
			if e == nil {
				c := r.Envelopes[g.idx]
				c.Points = append([]EnvelopeSegment(nil), c.Points...)
				e = &c
				x.egOv[g.idx] = e
			}
			pt := &e.Points[g.pt]
			switch g.dest {
			case ModDestEnvelopeTime:
				pt.Time = math.Min(math.Max(pt.Time+g.value, 0), 100)
			case ModDestEnvelopeLevel:
				pt.Level = math.Min(math.Max(pt.Level+g.value, -1), 1)
			default:
				pt.Shape = math.Min(math.Max(pt.Shape+g.value, -20), 20)
			}
		}
	}
	if lfos != nil {
		b := w.lfos
		b.def = lfos
		for i := 0; i < b.n; i++ {
			l := &lfos[i]
			l.Delay = math.Min(math.Max(l.Delay, 0), 100)
			l.Fade = math.Min(math.Max(l.Fade, 0), 100)
			b.cur[i].ph = wtWrap(l.Phase)
		}
	}
}

// envelope is the envelope i of the voice: its note on copy, or e.
func (w *wtMods) envelope(i int, e *RegionEnvelope) *RegionEnvelope {
	if w == nil || w.ext == nil || i >= len(w.ext.egOv) || w.ext.egOv[i] == nil {
		return e
	}
	return w.ext.egOv[i]
}

// delayMod is the seconds that the modulators of ModDestDelay add to the
// delay of r for a note on, from the controllers of channel params p.
func (e *wtEngine) delayMod(r *Region, key, velocity uint8, p *channelParams, x wtNoteX) float64 {
	var w wtMods
	have := false
	var sum float64
	for i := range r.Modulators {
		m := &r.Modulators[i]
		if m.Dest != ModDestDelay || m.constant() {
			continue
		}
		if !have {
			k, vel := int(key), int(velocity)
			if r.FixedKey >= 0 {
				k = r.FixedKey
			}
			if r.FixedVelocity >= 0 {
				vel = r.FixedVelocity
			}
			w.vel, w.key = uint8(min(max(vel, 0), 127)), uint8(min(max(k, 0), 127))
			w.x = x
			have = true
		}
		if v := w.output(m, nil, p); !math.IsNaN(v) && !math.IsInf(v, 0) {
			sum += v
		}
	}
	return sum
}

// wtAmpDyn is the state of a dynamic amplitude envelope.
type wtAmpDyn struct {
	mods   []*Modulator
	on     [6]float64 // the sums at note on, by destination from ModDestVolDelay.
	base   DAHDSR     // the envelope of the region.
	kh, kd float64    // key scaling of hold and decay.
}

// dynamicAmp follows the controllers with the volume envelope at age t.
func (v *wtVoice) dynamicAmp(p *channelParams, t float64) {
	w := v.m
	a := w.ext.amp
	running := v.r.DynamicVolumeRunning
	if (!v.keyed && (!running || !v.relEnv)) || v.amp != nil {
		return
	}
	var d [6]float64
	for _, m := range a.mods {
		d[m.Dest-ModDestVolDelay] += w.output(m, v, p)
	}
	tot := func(i int) float64 { return w.static[int(ModDestVolDelay)+i] - a.on[i] + d[i] }
	scale := func(base float64, i int) float64 {
		return base * centsToRatio(math.Min(math.Max(tot(i), -wtMaxTimecents), wtMaxTimecents))
	}
	e := &v.ve
	if !v.keyed {
		v.followRelease(scale(a.base.Release, 5), t)
		return
	}
	stage := 3
	switch {
	case t < e.Delay:
		stage = 0
	case t < e.Delay+e.Attack:
		stage = 1
	case t < e.Delay+e.Attack+v.volHold:
		stage = 2
	}
	if stage == 0 {
		e.Delay = math.Max(scale(a.base.Delay, 0), t)
		e.Attack = scale(a.base.Attack, 1)
	} else if stage == 1 && running {
		v.followAttack(scale(a.base.Attack, 1), t)
	}
	if stage <= 1 {
		e.Hold = scale(a.base.Hold, 2)
	} else if stage == 2 && running {
		v.followHold(scale(a.base.Hold, 2), a.kh, t)
	}
	if stage <= 2 {
		e.Decay = scale(a.base.Decay, 3)
	} else if running && v.r.VolumeCurve == VolumeCurveARIA {
		v.followDecay(scale(a.base.Decay, 3), a.kd, t)
	}
	e.Release = scale(a.base.Release, 5)
	v.volHold, v.volDecay = e.Hold*a.kh, e.Decay*a.kd
	v.volDecayDone = v.decayDone()
}

// followDecay changes a VolumeCurveARIA decay under way at age t to the
// decay time d (before key scaling kd): the decay continues from its
// current gain at the new rate (C: matches the sforzando render;
// sforzando 1.982 renders with ampeg_dynamic=1 match within about 0.5
// dB).
func (v *wtVoice) followDecay(d, kd, t float64) {
	e := &v.ve
	if d == e.Decay {
		return
	}
	at := t - e.Delay - e.Attack - v.volHold
	if at > 0 {
		v.decGain = v.ariaDecay(at)
		v.decAt, v.decSet = at, true
	}
	e.Decay = d
	v.volDecay = d * kd
}

// followRelease changes a release under way at age t to the release time
// d: the release continues from its current level at the new rate (C:
// matches the sforzando render; sforzando 1.982 renders with
// ampeg_dynamic=1 match within about 0.5 dB).
func (v *wtVoice) followRelease(d, t float64) {
	rel := math.Max(d, wtMinRelease)
	if v.r.VolumeCurve == VolumeCurveARIA {
		rel *= wtSilenceDB / ariaEnvDB
	}
	if rel == v.relTime {
		return
	}
	v.relAtten = math.Min(v.relAtten+wtSilenceDB*(t-v.relT)/v.relTime, wtSilenceDB)
	v.relT, v.relTime = t, rel
	v.ve.Release = d
}

// followAttack changes an attack under way at age t to the attack time d: the
// attack keeps the fraction it has done and plays the rest at the new time,
// so the gain continues from its current value (C: matches the sforzando
// render; sforzando 1.982 renders with ampeg_dynamic=1 match within 0.2 dB
// outside a 10 ms transition). The envelope start moves so that the later
// stages follow.
func (v *wtVoice) followAttack(d, t float64) {
	e := &v.ve
	if d == e.Attack {
		return
	}
	done := (t - e.Delay) / e.Attack
	e.Delay = t - done*d
	e.Attack = d
}

// followHold changes a hold under way at age t to the hold time d (before
// key scaling kh) in the same way: the hold keeps the fraction it has done
// and the rest lasts that fraction of the new time (C: matches the
// sforzando render; sforzando 1.982 renders match within 0.2 dB outside a
// 10 ms transition).
func (v *wtVoice) followHold(d, kh, t float64) {
	e := &v.ve
	h := d * kh
	if h == v.volHold {
		return
	}
	done := (t - e.Delay - e.Attack) / v.volHold
	e.Delay = t - e.Attack - done*h
	e.Hold = d
}
