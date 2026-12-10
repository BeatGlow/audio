package synth

import "math"

// wtEG is the state of one [RegionEnvelope] of a voice. The envelope is a
// function of the voice age: held, it walks the points from level 0 and
// stops at the sustain point. At note off the envelope leaves the held
// path and continues from its current level toward the points after the
// sustain point, to the last one. The first of those segments takes the
// Time of the point it ends at, whatever part of the held path was done, so
// a key released before the sustain point skips the points up to it. An
// envelope without a sustain point (negative, or past the last point) is
// not changed by note off.
//
// An amplitude envelope also fades from its last level to 0 over
// wtMinRelease once the released path is done, so the voice ends without a
// click.
type wtEG struct {
	e  *RegionEnvelope
	lv float64 // level at the latest tick.

	rel    bool
	tr, l0 float64 // age and level at note off.
	end    float64 // age at which a released amplitude envelope is done.

	// A cut (a stolen voice) fades the amplitude envelope to 0 from cutG
	// at cutT over cutDur seconds.
	cutT, cutG, cutDur float64
}

// egLerp is the level on the way from prev to the end of point p at the
// fraction x of its time, bent by its shape.
func egLerp(prev float64, p *EnvelopeSegment, x float64) float64 {
	return prev + (p.Level-prev)*egShape(x, p.Shape)
}

// egShape bends x from 0 to 1 by s: linear for 0, slow then fast for a
// positive s and fast then slow for a negative one, (e^(sx)-1)/(e^s-1).
func egShape(x, s float64) float64 {
	if s > -1e-6 && s < 1e-6 || s != s {
		return x
	}
	s = math.Min(math.Max(s, -20), 20)
	return math.Expm1(s*x) / math.Expm1(s)
}

// hasSustain reports whether the envelope has a sustain point.
func (g *wtEG) hasSustain() bool { return g.e.Sustain >= 0 && g.e.Sustain < len(g.e.Points) }

// walk follows the points from index from, starting at level prev, for d
// seconds. It stops after the point last.
func (g *wtEG) walk(from, last int, prev, d float64) float64 {
	pts := g.e.Points
	for i := from; i <= last; i++ {
		p := &pts[i]
		if d < p.Time {
			return egLerp(prev, p, d/p.Time)
		}
		d -= p.Time
		prev = p.Level
	}
	return prev
}

// sumTime is the time of the points from through last.
func (g *wtEG) sumTime(from, last int) float64 {
	var s float64
	for i := from; i <= last; i++ {
		s += math.Max(g.e.Points[i].Time, 0)
	}
	return s
}

// held is the level at age t of a key that stays down.
func (g *wtEG) held(t float64) float64 {
	last := len(g.e.Points) - 1
	if g.hasSustain() {
		last = g.e.Sustain
	}
	return g.walk(0, last, 0, t)
}

// at is the level at age t, from -1 to 1.
func (g *wtEG) at(t float64) float64 {
	n := len(g.e.Points)
	if n == 0 {
		return 0
	}
	if !g.rel || t < g.tr {
		return g.held(t)
	}
	if !g.hasSustain() {
		l := g.held(t)
		if g.e.Amplitude {
			l *= egFade(t, g.end-wtMinRelease)
		}
		return l
	}
	l := g.walk(g.e.Sustain+1, n-1, g.l0, t-g.tr)
	if g.e.Amplitude {
		l *= egFade(t, g.tr+g.sumTime(g.e.Sustain+1, n-1))
	}
	return l
}

// egFade is the factor of the fade that starts at age from.
func egFade(t, from float64) float64 {
	return math.Min(math.Max(1-(t-from)/wtMinRelease, 0), 1)
}

// noteOff leaves the held path at age t.
func (g *wtEG) noteOff(t float64) {
	n := len(g.e.Points)
	g.rel, g.tr, g.l0 = true, t, g.held(t)
	if g.hasSustain() {
		g.end = t + g.sumTime(g.e.Sustain+1, n-1) + wtMinRelease
	} else {
		g.end = math.Max(t, g.sumTime(0, n-1)) + wtMinRelease
	}
}

// ampGain is the gain of an amplitude envelope at age t.
func (g *wtEG) ampGain(t float64) float64 {
	if g.cutDur > 0 {
		return math.Max(g.cutG*(1-(t-g.cutT)/g.cutDur), 0)
	}
	l := g.at(t)
	if !(l > 0) {
		return 0
	}
	return math.Min(l, 1)
}

// ampDone reports whether the voice of an amplitude envelope has ended at
// age t: it faded out after a cut, passed the last point after note off,
// or reached the end of an envelope without sustain at level 0.
func (g *wtEG) ampDone(t float64) bool {
	switch {
	case g.cutDur > 0 && t >= g.cutT+g.cutDur:
		return true
	case g.rel:
		return t >= g.end
	case !g.hasSustain():
		return t >= g.sumTime(0, len(g.e.Points)-1) && g.ampGain(t) == 0
	}
	return false
}

// startEnvelopes sets up the envelopes of a new voice. An amplitude
// envelope replaces the volume envelope: the voice treats its first point
// as the attack for stealing.
func (v *wtVoice) startEnvelopes() {
	r := v.r
	v.egs = make([]wtEG, len(r.Envelopes))
	for i := range r.Envelopes {
		e := v.m.envelope(i, &r.Envelopes[i])
		v.egs[i].e = e
		if e.Amplitude && v.amp == nil && len(e.Points) > 0 {
			v.amp = &v.egs[i]
			v.ve = DAHDSR{Attack: math.Max(e.Points[0].Time, 0), Release: wtMinRelease}
		}
	}
}

// egTick stores the level of every envelope at age t, for the modulators.
func (v *wtVoice) egTick(t float64) {
	for i := range v.egs {
		v.egs[i].lv = v.egs[i].at(t)
	}
}

// egValue is the level of the envelope in.Index at the latest tick, mapped
// by the input. It is 0 at note on, before the voice has run.
func (v *wtVoice) egValue(in *ModInput) float64 {
	if v == nil || int(in.Index) >= len(v.egs) {
		return 0
	}
	return in.shapeSigned(v.egs[in.Index].lv)
}

// egNoteOff is the note off of the envelopes at age t. g is the gain of
// the voice just before, and cut the fade time of a stolen voice.
func (v *wtVoice) egNoteOff(t, g, cut float64, keyed bool) {
	if keyed {
		for i := range v.egs {
			v.egs[i].noteOff(t)
		}
	}
	if a := v.amp; a != nil && cut > 0 {
		if rem := a.cutT + a.cutDur - t; a.cutDur <= 0 || cut < rem {
			a.cutT, a.cutG, a.cutDur = t, g, cut
		}
	}
}
