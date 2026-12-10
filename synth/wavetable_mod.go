package synth

import "math"

// wtModDests is the size of the per-destination sums of a voice.
const wtModDests = int(ModDestSampleStart) + 1

// wtMaxTimecents bounds the sum of the timecent modulators of an envelope
// time, so that a hostile bank cannot push a time to infinity.
const wtMaxTimecents = 24000

// wtMods is the modulator state of one voice. A voice has it only when its
// region has modulators, so a region without them costs nothing per tick.
//
// The modulators of a region are sorted at note on:
//   - the note on destinations (envelope times, sustains and
//     ModDestSampleStart) are summed once into static, from the controller
//     values of that moment;
//   - the realtime destinations whose inputs are only the velocity and the
//     key are summed once into static as well;
//   - the realtime modulators with a controller input (a control change,
//     the wheel, either pressure or the bend range) go to dyn and are
//     summed again at every control tick, on top of static.
type wtMods struct {
	vel, key uint8 // the effective velocity and key of the note.
	x        wtNoteX
	full     bool // Region.FullScaleInputs.

	static [wtModDests]float64
	sum    [wtModDests]float64 // static plus dyn, at the latest tick.
	dyn    []*Modulator

	// filter is set when a modulator targets a filter destination, so that
	// an open filter still runs.
	filter bool
	// qMod is set when a modulator targets ModDestFilterQ.
	qMod bool
	// lfoMod is set per LFO (modulation, vibrato) when a modulator targets
	// its frequency. The phase of such an LFO is integrated over time, as a
	// frequency that changes would otherwise make it jump.
	lfoMod [2]bool
	lfo    [2]wtLFOState

	// live is set when a modulator reads one of the envelope or LFO
	// sources, so that eval computes their values. vibRead is set when the
	// vibrato LFO is one of them.
	live, vibRead bool
	// volEnv and modEnv are the envelope levels of the tick being
	// evaluated. modLFO and vibLFO are the LFO values of the previous
	// tick: the LFO frequency can itself be modulated, so the current
	// value is known only after the modulators are summed.
	volEnv, modEnv, modLFO, vibLFO float64

	// lfos is the state of Region.LFOs, nil when no modulator uses them.
	lfos *wtLFOs

	// The modulators of Region.EQ bands, which are past wtModDests. The
	// static sums (indexed by band, then frequency, bandwidth and gain)
	// are added to the band at note on; eqDyn are summed into eqSum at every
	// tick. eqDyn[i] and eqDynGain[i] tell that band i has one, and one
	// for its gain.
	eqStatic, eqSum  [wtMaxEQ][3]float64
	eqMods           []*Modulator
	eqDyn, eqDynGain [wtMaxEQ]bool
	// f2Cut (cents) and f2Q (dB) are the sums of the modulators of
	// ModDestFilter2Cutoff and ModDestFilter2Q at the latest tick: f2CutS and f2QS
	// hold the ones with only a velocity or key input, f2 lists the others.
	f2Cut, f2Q   float64
	f2CutS, f2QS float64
	f2           []*Modulator
	// ext is the note on generator and dynamic envelope state, nil when
	// no modulator uses them.
	ext *wtNoteOn
}

// wtLFOState is the phase of an LFO with a modulated frequency: the
// committed phase at time t, and the pending one that eval computed.
type wtLFOState struct {
	t, ph, nt, nph float64
}

func wtRealtimeDest(d ModDest) bool { return d >= ModDestPitch && d <= ModDestVibLFOFrequency }
func wtNoteOnDest(d ModDest) bool   { return d >= ModDestVolDelay && d <= ModDestSampleStart }

// wtStaticSource reports whether a source never changes while the note
// plays.
func wtStaticSource(s ModSource) bool {
	return s.NoteConstant()
}

// newWtMods sorts the modulators of r for a note with the effective
// velocity vel and key. It returns nil when none of them has an effect.
func newWtMods(r *Region, vel, key int, p *channelParams, x wtNoteX) *wtMods {
	w := &wtMods{vel: uint8(min(max(vel, 0), 127)), key: uint8(min(max(key, 0), 127)), x: x, full: r.FullScaleInputs}
	used := false
	for i := range r.Modulators {
		m := &r.Modulators[i]
		rt, on := wtRealtimeDest(m.Dest), wtNoteOnDest(m.Dest)
		lf := m.Dest == ModDestLFOFrequency && int(m.DestIndex) < min(len(r.LFOs), wtMaxLFO)
		eq := wtEQDest(m.Dest) && int(m.DestIndex) < min(len(r.EQ), wtMaxEQ)
		f2 := m.Dest == ModDestFilter2Cutoff || m.Dest == ModDestFilter2Q
		gn := wtGenDest(m.Dest)
		if (!rt && !on && !lf && !eq && !f2 && !gn) || m.constant() {
			continue
		}
		used = true
		for _, src := range [2]ModSource{m.Source.Source, m.AmountSource.Source} {
			switch src {
			case ModSourceVolEnv, ModSourceModEnv, ModSourceModLFO, ModSourceVibLFO:
				w.live = true
				w.vibRead = w.vibRead || src == ModSourceVibLFO
			case ModSourceLFO:
				w.lfoBank(r)
			}
		}
		switch m.Dest {
		case ModDestFilterCutoff, ModDestModLFOToFilter, ModDestModEnvToFilter:
			w.filter = true
		case ModDestFilterQ:
			w.filter, w.qMod = true, true
		case ModDestModLFOFrequency:
			w.lfoMod[0] = true
		case ModDestVibLFOFrequency:
			w.lfoMod[1] = true
		}
		if lf {
			w.addLFOFreq(r, m)
			continue
		}
		if eq {
			w.addEQ(m)
			continue
		}
		if f2 {
			w.addFilter2(m, p)
			continue
		}
		if gn {
			w.addGen(m, p)
			continue
		}
		if on || (wtStaticSource(m.Source.Source) && wtStaticSource(m.AmountSource.Source)) {
			o := w.output(m, nil, p)
			w.static[m.Dest] += o
			if r.DynamicVolumeEnvelope && wtAmpDest(m.Dest) && m.Dest != ModDestVolSustain && (m.Dest != ModDestVolDelay || r.DynamicVolumeRunning) && (!wtStaticSource(m.Source.Source) || !wtStaticSource(m.AmountSource.Source)) {
				w.addAmpDyn(m, o)
			}
		} else {
			w.dyn = append(w.dyn, m)
		}
	}
	if !used {
		return nil
	}
	return w
}

// output is Amount times the mapped inputs. v supplies the poly pressure
// and is nil at note on, when it is zero.
func (w *wtMods) output(m *Modulator, v *wtVoice, p *channelParams) float64 {
	a := w.input(&m.AmountSource, v, p)
	if a == 0 {
		return 0
	}
	return m.Amount * w.input(&m.Source, v, p) * a
}

// input maps one source. A ModSourceNone input is the constant 1.
func (w *wtMods) input(in *ModInput, v *wtVoice, p *channelParams) float64 {
	i, hi := 0, 127
	switch in.Source {
	case ModSourceNone:
		return 1
	case ModSourceVelocity:
		i = int(w.vel)
	case ModSourceKey:
		i = int(w.key)
	case ModSourcePolyPressure:
		if v != nil {
			i = int(v.pressure)
		}
	case ModSourceChannelPressure:
		i = int(p.pressure)
	case ModSourcePitchWheel:
		i, hi = int(min(p.wheel, bendMax)), bendMax
	case ModSourcePitchWheelSensitivity:
		i = int(math.Round(math.Min(math.Max(p.bendRange, 0), 127)))
	case ModSourceCC:
		i = int(p.cc[in.CC&127])
	case ModSourceRandom:
		return in.shapeUnit(w.x.uni)
	case ModSourceRandomBipolar:
		return in.shapeSigned(w.x.bip)
	case ModSourceAlternate:
		return in.shapeUnit(float64(w.x.alt))
	case ModSourceKeyDelta, ModSourceKeyDeltaAbs:
		d := float64(w.x.delta)
		if in.Source == ModSourceKeyDeltaAbs {
			d = math.Abs(d)
		}
		if in.Negative {
			d = -d
		}
		return d
	case ModSourceVolEnv:
		return in.shapeUnit(w.liveValue(v, &w.volEnv))
	case ModSourceModEnv:
		return in.shapeUnit(w.liveValue(v, &w.modEnv))
	case ModSourceModLFO:
		return in.shapeSigned(w.liveValue(v, &w.modLFO))
	case ModSourceVibLFO:
		return in.shapeSigned(w.liveValue(v, &w.vibLFO))
	case ModSourceEnvelope:
		return v.egValue(in)
	case ModSourceLFO:
		if v == nil || w.lfos == nil {
			return 0
		}
		return in.shapeSigned(w.lfos.source(in.Index))
	default:
		return 0
	}
	if w.full && hi == 127 && len(in.Table) == 0 && !in.Bipolar && in.Curve == ModCurveLinear {
		if in.Negative {
			i = hi - i
		}
		return float64(i) / 127
	}
	return in.shape(i, hi)
}

// liveValue is the envelope or LFO value at *p, or 0 at note on (v is nil),
// before the voice has run.
func (w *wtMods) liveValue(v *wtVoice, p *float64) float64 {
	if v == nil {
		return 0
	}
	return *p
}

// shapeUnit maps x from 0 to 1 like shape maps an index: Negative reverses
// it, a table is indexed by round(x*127), and a bipolar input maps 2x-1 for
// linear and mirrors the other curves around 0.5.
func (in *ModInput) shapeUnit(x float64) float64 {
	x = math.Min(math.Max(x, 0), 1)
	if in.Negative {
		x = 1 - x
	}
	if len(in.Table) > 0 {
		u := float64(in.Table[min(int(math.Round(x*127)), len(in.Table)-1)])
		if in.Bipolar {
			return 2*u - 1
		}
		return u
	}
	if !in.Bipolar {
		switch in.Curve {
		case ModCurveConcave:
			return wtConcave(x)
		case ModCurveConvex:
			return wtConvex(x)
		case ModCurveSwitch:
			if x >= 0.5 {
				return 1
			}
			return 0
		}
		return x
	}
	return in.curveSigned(2*x - 1)
}

// shapeSigned maps an LFO value s from -1 to 1. It is bipolar by nature, so
// Bipolar has no effect: Negative inverts it, a table maps (s+1)/2 to 2u-1,
// and a curve applies to |s|, mirrored below 0.
func (in *ModInput) shapeSigned(s float64) float64 {
	s = math.Min(math.Max(s, -1), 1)
	if in.Negative {
		s = -s
	}
	if len(in.Table) > 0 {
		u := float64(in.Table[min(int(math.Round((s+1)/2*127)), len(in.Table)-1)])
		return 2*u - 1
	}
	return in.curveSigned(s)
}

// curveSigned applies the curve to |s| and mirrors it for negative s.
func (in *ModInput) curveSigned(s float64) float64 {
	switch in.Curve {
	case ModCurveConcave:
		return math.Copysign(wtConcave(math.Abs(s)), s)
	case ModCurveConvex:
		return math.Copysign(wtConvex(math.Abs(s)), s)
	case ModCurveSwitch:
		if s >= 0 {
			return 1
		}
		return -1
	}
	return s
}

// shape is the SoundFont 2.04 section 8.2.1 mapping of an input index i
// from 0 to hi (127, or 16383 for the wheel). The unipolar linear and
// switch curves read the index over the range hi+1 (the spec's x/128);
// concave and convex read it over hi, so that the top index is exactly 1
// and the concave curve is the velocity curve of section 8.4.1. Negative
// reverses the index first (hi-i). A bipolar input maps 2x-1 for linear,
// and for the other curves applies the unipolar curve to the distance from
// the center, mirrored below it.
func (in *ModInput) shape(i, hi int) float64 {
	if in.Negative {
		i = hi - i
	}
	if len(in.Table) > 0 {
		idx := i
		if hi > 127 {
			idx = i >> 7
		}
		u := float64(in.Table[min(idx, len(in.Table)-1)])
		if in.Bipolar {
			return 2*u - 1
		}
		return u
	}
	rng := float64(hi + 1)
	if !in.Bipolar {
		switch in.Curve {
		case ModCurveConcave:
			return wtConcave(float64(i) / float64(hi))
		case ModCurveConvex:
			return wtConvex(float64(i) / float64(hi))
		case ModCurveSwitch:
			if float64(i) >= rng/2 {
				return 1
			}
			return 0
		}
		return float64(i) / rng
	}
	s := 2*float64(i)/rng - 1
	switch in.Curve {
	case ModCurveConcave:
		return math.Copysign(wtConcave(math.Abs(s)), s)
	case ModCurveConvex:
		return math.Copysign(wtConvex(math.Abs(s)), s)
	case ModCurveSwitch:
		if s >= 0 {
			return 1
		}
		return -1
	}
	return s
}

// wtConcave is -(40/96) log10(1-x) from 0 to 1, 1 at x = 1.
func wtConcave(x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	return math.Min(-40.0/96*math.Log10(1-x), 1)
}

func wtConvex(x float64) float64 { return 1 - wtConcave(1-x) }

// evalMods sums the modulators for the control tick that eval is
// computing, and returns the sums by destination. It returns nil for a
// voice without modulators. It also sets the send amounts of the voice.
func (v *wtVoice) evalMods(p *channelParams) *[wtModDests]float64 {
	w := v.m
	if w == nil {
		return nil
	}
	if w.lfos != nil {
		w.lfos.step(w, v, p)
	}
	if len(w.dyn) == 0 {
		w.sum = w.static
	} else {
		w.sum = w.static
		for _, m := range w.dyn {
			w.sum[m.Dest] += w.output(m, v, p)
		}
	}
	if v.f2 != nil {
		w.f2Cut, w.f2Q = w.f2CutS, w.f2QS
		for _, m := range w.f2 {
			w.addF2(m, w.output(m, v, p))
		}
	}
	v.reverbMod, v.chorusMod = w.sum[ModDestReverbSend], w.sum[ModDestChorusSend]
	if len(w.eqMods) > 0 {
		w.sumEQ(v, p)
	}
	return &w.sum
}

// commitMods stores the LFO phases that the last eval computed, once its
// target is the one the voice ramps toward.
func (v *wtVoice) commitMods() {
	if w := v.m; w != nil {
		if w.lfos != nil {
			w.lfos.commit()
		}
		for i := range w.lfo {
			if w.lfoMod[i] {
				w.lfo[i].t, w.lfo[i].ph = w.lfo[i].nt, w.lfo[i].nph
			}
		}
	}
}

// lfoValue is the LFO i (0 modulation, 1 vibrato) at age t seconds with its
// frequency shifted by cents. A frequency of 0 stands for 0 absolute cents
// (8.176 Hz), the SoundFont default, so that the shift has something to act
// on. The result is clamped to the SoundFont frequency range, 1 mHz to 100 Hz.
func (w *wtMods) lfoValue(i int, t float64, l LFO, cents float64) float64 {
	f := l.Frequency
	if f <= 0 {
		f = absCentsBase
	}
	f = math.Min(math.Max(f*centsToRatio(cents), 0.001), 100)
	s := &w.lfo[i]
	ph := s.ph + f*(math.Max(t, l.Delay)-math.Max(s.t, l.Delay))
	s.nt, s.nph = t, ph
	return lfoFade(lfoPhase(l.Wave, ph-math.Floor(ph)), t-l.Delay, l.Fade)
}

// modLFO is the modulation LFO at age t.
func (v *wtVoice) modLFO(t float64, m *[wtModDests]float64) float64 {
	if m != nil && v.m.lfoMod[0] {
		return v.m.lfoValue(0, t, v.r.ModulationLFO, m[ModDestModLFOFrequency])
	}
	return lfoValueAt(t, v.r.ModulationLFO)
}

// vibLFO is the vibrato LFO at age t.
func (v *wtVoice) vibLFO(t float64, m *[wtModDests]float64) float64 {
	l := v.r.VibratoLFO
	if m != nil && v.m.lfoMod[1] {
		return v.m.lfoValue(1, t, l, m[ModDestVibLFOFrequency])
	}
	if l.Frequency <= 0 {
		l.Frequency = wtVibratoHz
	}
	return lfoValueAt(t, l)
}

// attenGain is the gain of the modulated attenuation, relative to the
// region attenuation that the voice already applies. defaults is the
// attenuation of the engine's default velocity, volume and expression
// curves, which the voice also applies: they are SoundFont 2.04 default
// modulators (8.4), so a modulator that replaces one with a smaller amount
// is a negative difference down to -defaults. The total attenuation with
// them stays at 0 dB or more and the region's with the modulators at 144
// dB or less (SF2 initialAttenuation, 1440 cB); with Region.Boost it may
// fall to -144 dB.
func attenGain(r *Region, mod, defaults float64) float64 {
	floor := -defaults
	if r.Boost {
		floor = -144
	}
	total := math.Min(math.Max(r.Attenuation+mod, floor), 144)
	return math.Exp(-(total - r.Attenuation) * ln10over20)
}

// wtModQ is the modulated resonance in dB, clamped to 0 to 96 dB.
func wtModQ(r *Region, mod float64) float64 {
	return math.Min(math.Max(r.FilterQ+mod, 0), 96)
}

// applyNoteOn adds the note on destinations to the envelope copies of the
// voice. Times scale by 2^(timecents/1200); sustains add dB for the volume
// envelope and a fraction for the modulation envelope, clamped.
func (w *wtMods) applyNoteOn(ve, me *DAHDSR) {
	scale := func(t *float64, d ModDest) {
		if tc := w.static[d]; tc != 0 {
			*t *= centsToRatio(math.Min(math.Max(tc, -wtMaxTimecents), wtMaxTimecents))
		}
	}
	scale(&ve.Delay, ModDestVolDelay)
	scale(&ve.Attack, ModDestVolAttack)
	scale(&ve.Hold, ModDestVolHold)
	scale(&ve.Decay, ModDestVolDecay)
	scale(&ve.Release, ModDestVolRelease)
	scale(&me.Delay, ModDestModDelay)
	scale(&me.Attack, ModDestModAttack)
	scale(&me.Hold, ModDestModHold)
	scale(&me.Decay, ModDestModDecay)
	scale(&me.Release, ModDestModRelease)
	ve.Sustain = math.Min(math.Max(ve.Sustain+w.static[ModDestVolSustain], 0), wtSilenceDB)
	me.Sustain = math.Min(math.Max(me.Sustain+w.static[ModDestModSustain], 0), 1)
}

// sampleStart is the frame offset that ModDestSampleStart adds to
// Region.Start.
func (w *wtMods) sampleStart() int {
	return int(math.Round(math.Min(math.Max(w.static[ModDestSampleStart], -1<<30), 1<<30)))
}

// polyPressure stores the pressure of a held key for the modulators that
// read ModSourcePolyPressure. The voices take it at their next control tick.
func (e *wtEngine) polyPressure(channel, key, value uint8) {
	channel &= 15
	for i := range e.voices {
		v := &e.voices[i]
		if v.used && v.keyed && !v.up && v.channel == channel && v.key == key {
			v.pressure = value
		}
	}
}

// resetPolyPressure sets the poly pressure of every voice of a channel to
// 0, the fading ones included.
func (e *wtEngine) resetPolyPressure(channel uint8) {
	channel &= 15
	for _, vs := range [][]wtVoice{e.voices[:], e.fades[:]} {
		for i := range vs {
			if vs[i].used && vs[i].channel == channel {
				vs[i].pressure = 0
			}
		}
	}
}
