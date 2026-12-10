package synth

import "math"

const (
	// wtSilenceDB is the attenuation at which a volume envelope counts as
	// finished: -100 dB, the SoundFont 2.04 range of the envelope.
	wtSilenceDB = 100.0
	// wtMinRelease is the shortest release the voice uses in seconds,
	// about the limit of the SoundFont timecent range and enough to avoid a
	// click.
	wtMinRelease = 0.001
	// wtVibratoHz stands in for a vibrato LFO frequency of 0, so that the
	// modulation wheel has an effect: 0 absolute cents, 8.176 Hz.
	wtVibratoHz = absCentsBase
	// wtModWheelCents is the vibrato depth of CC 1 at 127 (SF2 8.4.3).
	wtModWheelCents = 50.0
	// wtMaxPitchCents limits the pitch of a voice relative to the native
	// rate of its sample to plus and minus ten octaves (a factor of 1024).
	// Region data from an untrusted bank can ask for much more; beyond this
	// the pitch is no longer musical, and the voice would have to skip
	// thousands of loop lengths per frame.
	wtMaxPitchCents = 12000.0
	// ariaEnvNepers is the fall of the ARIA volume envelope over one decay
	// or release time, 15 ln 2 (90.31 dB), tag C: matches the sforzando
	// render; sforzando 1.982 renders of ampeg_release=1 and ampeg_decay=1
	// with ampeg_sustain=0 fall 90.1 and 90.8 dB per second (least
	// squares).
	ariaEnvNepers = 15 * math.Ln2
	// ariaEnvDB is ariaEnvNepers in dB.
	ariaEnvDB = ariaEnvNepers / ln10over20
)

// wtTarget is the control-rate state a voice ramps toward.
type wtTarget struct {
	gl, gr float32
	rs, cs float32 // reverb and chorus send.
	inc    float64
	coef   [5]float64 // b0, b1, b2, a1, a2.
}

// wtVoice plays one region of a sample. All its time dependent values are
// functions of the voice age, evaluated every wtControl frames.
type wtVoice struct {
	used, keyed bool
	up          bool // the key went up and a pedal holds the voice (keyUp).
	channel     uint8
	key         uint8 // played key, for note off.
	class       int
	stamp       uint64
	startPos    int64 // engine frame of the note on.

	r    *Region
	data []float32

	// ve and me are the envelopes of the region after the note on
	// modulators. m is nil for a region without modulators. pressure is the
	// poly pressure of the key. reverbMod and chorusMod are the send
	// amounts the modulators add to Region.ReverbSend and ChorusSend (0 to
	// 1 units, not clamped), as of the latest control tick.
	ve, me               DAHDSR
	m                    *wtMods
	egs                  []wtEG // the envelopes of Region.Envelopes.
	eq                   *wtEQ  // the equalizer bands, nil for none.
	amp                  *wtEG  // the amplitude envelope, replacing ve.
	pressure             uint8
	reverbMod, chorusMod float64

	// Playback range and loop in sample frames.
	end                  float64
	loopStart, loopEnd   float64
	loopLen              int
	looping, sustainLoop bool
	safeEnd              int // fast interpolation path while index+2 < safeEnd.
	dataEnd              int // number of readable frames.
	phase                float64

	rate      float64 // output rate in Hz.
	sampRatio float64 // sample rate over output rate.
	keyCents  float64 // pitch from key, scale and tuning.
	velGain   float64 // velocity and region attenuation.
	velAtten  float64 // dB of the default velocity curve in velGain.
	// extraAtten is attenuation in dB on top of the region's, for release
	// trigger voices. The engine sets it just before start, which reads it
	// and clears it.
	extraAtten float64
	// draw is the per-note variation, read by start like extraAtten.
	draw wtDraw
	// oneShot voices ignore note on and note off of their key: release
	// trigger voices and Region.OneShot.
	oneShot   bool
	velCutoff float64 // cents added to the filter cutoff by the velocity.
	baseCents float64 // filter cutoff in absolute cents.
	filterQ   float64 // resonance in dB, 0 to 96.
	filtering bool
	f2        *wtFilter2 // the second filter, nil without one.
	// f1x holds the z1, z2 of the copies of the first filter after the
	// first one (Region.FilterStages); nil with one stage.
	f1x [][2]float64

	spread     float64 // channel mix of a stereo pair voice, see wavetable_stereo.go.
	paired     bool    // half of a stereo pair.
	panCC      int     // channel pan the cached gains belong to, -1 when none.
	panAdd     float64 // modulated pan the cached gains belong to.
	panL, panR float64

	// Envelope times in seconds after key scaling.
	volHold, volDecay, volDecayDone float64
	modHold, modDecay               float64
	volSustain, modSustain          float64

	relT, relAtten, relMod float64
	relTime                float64
	// relEnv is set while the release follows the region's release time
	// (not a cut), so that a dynamic envelope may change it.
	relEnv bool
	// decAt and decGain re-anchor a VolumeCurveARIA decay that a dynamic
	// envelope changed under way: the decay continues from gain decGain at
	// decAt seconds after the hold. decSet marks them valid.
	decAt, decGain float64
	decSet         bool

	// Ramped state.
	gl, gr, dgl, dgr float32
	rs, cs, drs, dcs float32 // effect sends and their ramps.
	tgt              float32 // larger target gain of the last control tick.
	inc, dinc        float64
	coef, dcoef      [5]float64
	z1, z2           float64

	// Control-rate caches. Each holds the result of a pure function for the
	// latest inputs, so a tick that repeats them skips the transcendental
	// call. They are valid only when the matching ok flag is set.
	chanOK         bool
	chanVol, chanE uint8   // volume and expression the chanGain belongs to.
	chanGain       float64 // concave volume times concave expression.
	attenOK        bool
	attenA, attenG float64 // volume envelope dB and its amplitude.
	ratioOK        bool
	ratioC, ratioR float64 // pitch cents and centsToRatio of it.
	lpOK           bool
	lpFC, lpQ      float64 // lowpass inputs and result.
	lpCoef         [5]float64
}

func (v *wtVoice) start(r *Region, s *SampleData, channel, key, velocity uint8, rate float64, pos int64, stamp uint64, p *channelParams) {
	extra, draw := v.extraAtten, v.draw
	*v = wtVoice{
		used: true, keyed: true,
		channel: channel, key: key, class: r.ExclusiveClass,
		stamp: stamp, startPos: pos,
		r: r, data: s.Data, rate: rate,
		relTime: wtMinRelease,
		oneShot: r.OneShot,
		panCC:   -1,
		spread:  draw.spread, paired: draw.paired,
	}
	k := int(key)
	if r.FixedKey >= 0 {
		k = r.FixedKey
	}
	vel := int(velocity)
	if r.FixedVelocity >= 0 {
		vel = r.FixedVelocity
	}
	vel = min(vel, 127)
	v.ve, v.me = r.VolumeEnvelope, r.ModulationEnvelope
	startOffset := 0
	if len(r.Modulators) > 0 {
		if v.m = newWtMods(r, vel, k, p, draw.x); v.m != nil {
			v.m.applyNoteOn(&v.ve, &v.me)
			v.m.seedLFOs(stamp)
			v.m.applyGen(r)
			startOffset = v.m.sampleStart()
		}
	}

	if len(r.Envelopes) > 0 {
		v.startEnvelopes()
	}
	if len(r.EQ) > 0 {
		v.eq = newWtEQ(r, v.m, rate)
	}

	n := len(s.Data)
	v.dataEnd = n
	start := min(max(r.Start+startOffset+draw.start, 0), n-1)
	end := r.End
	if end <= start || end > n {
		end = n
	}
	v.end = float64(end)
	v.phase = float64(start)
	v.safeEnd = end
	if r.Loop != RegionLoopNone && r.LoopStart >= 0 && r.LoopEnd <= n && r.LoopEnd-r.LoopStart >= 2 {
		v.looping = true
		v.sustainLoop = r.Loop == RegionLoopSustain
		v.loopStart, v.loopEnd = float64(r.LoopStart), float64(r.LoopEnd)
		v.loopLen = r.LoopEnd - r.LoopStart
		v.safeEnd = r.LoopEnd
	}
	sr := float64(s.RateHz)
	if sr <= 0 {
		sr = rate
	}
	v.sampRatio = sr / rate

	v.keyCents = float64(k-int(r.RootKey))*r.ScaleTuning + r.Tune + draw.cents

	// SF2 8.4.1: the velocity attenuates by 960 cB with the concave curve,
	// which is 40*log10(127/velocity) dB, an amplitude of (velocity/127)^2.
	v.velGain = math.Exp(-(r.Attenuation + extra - draw.gain) * ln10over20)
	if !r.NoDefaultVelocity {
		v.velGain *= concaveGain(vel)
		v.velAtten = gainToAtten(concaveGain(vel))
	}
	// An open filter still runs when an envelope or LFO sweeps it, from
	// 13500 cents (about 20 kHz), the SoundFont default.
	open := r.FilterCutoff <= 0 || r.FilterCutoff >= 20000
	if !open || r.ModEnvToFilter != 0 || r.ModLFOToFilter != 0 || (v.m != nil && v.m.filter) {
		v.filtering = true
		v.baseCents = wtOpenCutoffCents
		if !open {
			v.baseCents = 1200 * math.Log2(r.FilterCutoff/absCentsBase)
			// SF2 8.4.2: -2400 cents at velocity 0, linear to 0 at 127.
			// Only regions with a filter get it; an open filter stays
			// open at any velocity.
			if !r.NoDefaultVelocityFilter {
				v.velCutoff = -2400 * (1 - float64(vel)/127)
			}
		}
		v.filterQ = math.Min(math.Max(r.FilterQ, 0), 96)
	}
	if v.filtering && r.FilterStages > 1 {
		v.f1x = make([][2]float64, r.FilterStages-1)
	}
	if r.Filter2.Cutoff > 0 {
		v.initFilter2(r, v.filtering)
	}

	ve, me := &v.ve, &v.me
	kh := centsToRatio(float64(60-k) * r.KeyToVolHold)
	kd := centsToRatio(float64(60-k) * r.KeyToVolDecay)
	v.volHold, v.volDecay = ve.Hold*kh, ve.Decay*kd
	v.volSustain = math.Min(math.Max(ve.Sustain, 0), wtSilenceDB)
	v.volDecayDone = v.decayDone()
	v.modHold = me.Hold * centsToRatio(float64(60-k)*r.KeyToModHold)
	v.modDecay = me.Decay * centsToRatio(float64(60-k)*r.KeyToModDecay)
	v.modSustain = math.Min(math.Max(me.Sustain, 0), 1)
	if v.m != nil && v.m.ext != nil && v.m.ext.amp != nil {
		a := v.m.ext.amp
		a.base, a.kh, a.kd = r.VolumeEnvelope, kh, kd
	}

	t := v.eval(p, 0)
	if v.eq != nil {
		v.eq.start()
	}
	v.gl, v.gr, v.rs, v.cs, v.inc, v.coef = t.gl, t.gr, t.rs, t.cs, t.inc, t.coef
	if v.f2 != nil {
		v.f2.coef = v.f2.tcoef
	}
	v.setTargets(p, 0)
}

// concaveGain is the SF2 concave curve as an amplitude: (x/127)^2, with the
// floor at 96 dB. Zero gives silence.
func concaveGain(x int) float64 {
	if x <= 0 {
		return 0
	}
	g := float64(x) / 127
	if g *= g; g < 1.5848931924611136e-5 {
		return 1.5848931924611136e-5
	}
	return g
}

// chanGainOf is concaveGain(volume) * concaveGain(expression), cached while
// the channel volume and expression stay the same. With
// Region.NoDefaultExpression the expression is left out.
func (v *wtVoice) chanGainOf(p *channelParams) float64 {
	if !v.chanOK || v.chanVol != p.volume || v.chanE != p.expression {
		v.chanGain = concaveGain(int(p.volume))
		if !v.r.NoDefaultExpression {
			v.chanGain *= concaveGain(int(p.expression))
		}
		v.chanVol, v.chanE, v.chanOK = p.volume, p.expression, true
	}
	return v.chanGain
}

// attenAmp is exp(-a * ln10over20), cached for a repeated a: hold, sustain
// and a settled release keep the same attenuation for many ticks.
func (v *wtVoice) attenAmp(a float64) float64 {
	if !v.attenOK || v.attenA != a {
		v.attenA, v.attenG, v.attenOK = a, math.Exp(-a*ln10over20), true
	}
	return v.attenG
}

// pitchRatio is centsToRatio(c), cached for a repeated c.
func (v *wtVoice) pitchRatio(c float64) float64 {
	if !v.ratioOK || v.ratioC != c {
		v.ratioC, v.ratioR, v.ratioOK = c, centsToRatio(c), true
	}
	return v.ratioR
}

// lowpassOf is the filter of the cutoff fc in absolute cents, limited to 20
// Hz and 0.45 of the rate, and the resonance q in dB, cached for repeated
// inputs.
func (v *wtVoice) lowpassOf(fc, q float64) [5]float64 {
	if !v.lpOK || v.lpFC != fc || v.lpQ != q {
		v.lpCoef = resonantCoefs(v.r.FilterResonance, v.r.FilterType, filterHz(fc, v.rate), q, v.rate)
		v.lpFC, v.lpQ, v.lpOK = fc, q, true
	}
	return v.lpCoef
}

// level is the gain the voice ramps toward, not the one it has now: a voice
// that is still in its attack is on its way up.
func (v *wtVoice) level() float32 { return v.tgt }

// stealClass orders voices for stealing, lowest first: 0 for a released
// voice, 1 for a held voice past its delay and attack, 2 for a held voice
// that is still in its delay or attack, which is the voice of a note that
// just started.
func (v *wtVoice) stealClass(pos int64) int {
	if !v.keyed {
		return 0
	}
	e := &v.ve
	if float64(pos-v.startPos)/v.rate < e.Delay+e.Attack {
		return 2
	}
	return 1
}

// betterVictim reports whether a is a better voice to steal than b: lower
// class first; among released voices the oldest, otherwise the quietest.
func betterVictim(a, b *wtVoice, pos int64) bool {
	ca, cb := a.stealClass(pos), b.stealClass(pos)
	switch {
	case ca != cb:
		return ca < cb
	case ca == 0:
		return a.stamp < b.stamp
	}
	return a.level() < b.level()
}

// release starts the volume release. cut, when positive, is the fade time
// in seconds, shorter than the region release; it also applies to a voice
// that is already releasing.
func (v *wtVoice) release(pos int64, cut float64) {
	if !v.keyed && cut <= 0 {
		return
	}
	t := float64(pos-v.startPos) / v.rate
	g := v.volGain(t)
	v.relMod = v.modLevel(t)
	if v.egs != nil {
		v.egNoteOff(t, g, cut, v.keyed)
	}
	if v.keyed {
		v.relTime = math.Max(v.ve.Release, wtMinRelease)
		if v.r.VolumeCurve == VolumeCurveARIA {
			v.relTime *= wtSilenceDB / ariaEnvDB
		}
		v.relEnv = cut <= 0
		v.keyed = false
		if v.sustainLoop {
			v.looping = false
			v.safeEnd = int(v.end)
		}
	}
	v.relAtten = gainToAtten(g)
	v.relT = t
	if cut > 0 {
		v.relTime = math.Min(v.relTime, cut)
		v.relEnv = false
	}
}

func gainToAtten(g float64) float64 {
	if g <= 1e-5 {
		return wtSilenceDB
	}
	return math.Min(-math.Log(g)/ln10over20, wtSilenceDB)
}

// volGain is the volume envelope at age t seconds, as an amplitude. The
// attack is linear in amplitude, hold is at 1, decay and release follow
// the Region.VolumeCurve.
func (v *wtVoice) volGain(t float64) float64 {
	if v.amp != nil {
		return v.amp.ampGain(t)
	}
	if !v.keyed {
		a := v.relAtten + wtSilenceDB*(t-v.relT)/v.relTime
		if a >= wtSilenceDB {
			return 0
		}
		return v.attenAmp(a)
	}
	e := &v.ve
	if t < e.Delay {
		return 0
	}
	t -= e.Delay
	if t < e.Attack {
		return t / e.Attack
	}
	t -= e.Attack
	if t < v.volHold {
		return 1
	}
	t -= v.volHold
	if v.r.VolumeCurve == VolumeCurveARIA {
		return v.ariaDecay(t)
	}
	a := v.volSustain
	if v.volDecay > 0 {
		a = math.Min(wtSilenceDB*t/v.volDecay, a)
	}
	if a >= wtSilenceDB {
		return 0
	}
	return v.attenAmp(a)
}

// ariaDecay is the VolumeCurveARIA decay t seconds after the hold, as an
// amplitude: an exponential approach to the sustain, 0 below 100 dB.
func (v *wtVoice) ariaDecay(t float64) float64 {
	s := 0.0
	if v.volSustain < wtSilenceDB {
		s = v.attenAmp(v.volSustain)
	}
	if v.volDecay <= 0 || s >= 1 {
		return s
	}
	g0 := 1.0
	if v.decSet {
		g0, t = v.decGain, t-v.decAt
	}
	g := s + (g0-s)*math.Exp(-ariaEnvNepers*t/((1-s)*v.volDecay))
	if g < 1e-5 {
		return 0
	}
	return g
}

// decayDone is the age at which the decay ends: at the sustain for
// VolumeCurveDB, after 100 dB of the exponential for VolumeCurveARIA.
func (v *wtVoice) decayDone() float64 {
	d := v.ve.Delay + v.ve.Attack + v.volHold
	if v.volDecay > 0 {
		if v.r.VolumeCurve == VolumeCurveARIA {
			if v.decSet {
				d += v.decAt
			}
			return d + v.volDecay*wtSilenceDB/ariaEnvDB
		}
		d += v.volDecay * v.volSustain / wtSilenceDB
	}
	return d
}

// volLevel is the volume envelope at age t seconds as a level from 0 to 1:
// the attack fraction until the hold ends, then 1 less the attenuation over
// 96 dB, as ModSourceVolEnv defines it.
func (v *wtVoice) volLevel(t float64) float64 {
	if v.amp != nil {
		return v.amp.ampGain(t)
	}
	var a float64
	if !v.keyed {
		a = v.relAtten + wtSilenceDB*(t-v.relT)/v.relTime
	} else {
		e := &v.ve
		if t < e.Delay {
			return 0
		}
		t -= e.Delay
		if t < e.Attack {
			return t / e.Attack
		}
		t -= e.Attack
		if t < v.volHold {
			return 1
		}
		t -= v.volHold
		if v.r.VolumeCurve == VolumeCurveARIA {
			a = gainToAtten(v.ariaDecay(t))
		} else {
			a = v.volSustain
			if v.volDecay > 0 {
				a = math.Min(wtSilenceDB*t/v.volDecay, a)
			}
		}
	}
	return math.Min(math.Max(1-math.Min(a, wtSilenceDB)/96, 0), 1)
}

// modLevel is the modulation envelope at age t seconds, 0 to 1. The attack
// is linear, or convex with Region.ConvexModAttack; decay and release are
// linear with the time for the full range from 1 to 0, or follow the
// exponentials of VolumeCurveARIA with Region.ModulationCurve.
func (v *wtVoice) modLevel(t float64) float64 {
	e := &v.me
	aria := v.r.ModulationCurve == VolumeCurveARIA
	if !v.keyed {
		rel := math.Max(e.Release, wtMinRelease)
		if aria {
			return v.relMod * math.Exp(-ariaEnvNepers*(t-v.relT)/rel)
		}
		return math.Max(v.relMod-(t-v.relT)/rel, 0)
	}
	if t < e.Delay {
		return 0
	}
	t -= e.Delay
	if t < e.Attack {
		if v.r.ConvexModAttack {
			return wtConvex(t / e.Attack)
		}
		return t / e.Attack
	}
	t -= e.Attack
	if t < v.modHold {
		return 1
	}
	t -= v.modHold
	s := v.modSustain
	if v.modDecay <= 0 || s >= 1 {
		return s
	}
	if aria {
		return s + (1-s)*math.Exp(-ariaEnvNepers*t/((1-s)*v.modDecay))
	}
	return math.Max(1-t/v.modDecay, s)
}

// lfoValueAt is the LFO value, -1 to 1, at age t seconds. It starts at 0 and
// rises after the delay.
func lfoValueAt(t float64, l LFO) float64 {
	t -= l.Delay
	if t <= 0 || l.Frequency <= 0 {
		return 0
	}
	p := t * l.Frequency
	return lfoFade(lfoPhase(l.Wave, p-math.Floor(p)), t, l.Fade)
}

// lfoPhase is the LFO wave at phase p, 0 up to but not including 1.
func lfoPhase(w LFOWave, p float64) float64 {
	if w == LFOSine {
		return math.Sin(2 * math.Pi * p)
	}
	return trianglePhase(p)
}

// lfoFade scales the LFO value x by the fade-in, t seconds after the delay.
func lfoFade(x, t, fade float64) float64 {
	if fade > 0 && t < fade {
		return x * math.Max(t, 0) / fade
	}
	return x
}

// trianglePhase is the triangle at phase p, from 0 up to but not including 1.
func trianglePhase(p float64) float64 {
	switch {
	case p < 0.25:
		return 4 * p
	case p < 0.75:
		return 2 - 4*p
	}
	return 4*p - 4
}

// eval computes the gains, pitch ratio and filter coefficients at age t.
func (v *wtVoice) eval(p *channelParams, t float64) wtTarget {
	r := v.r
	if v.m != nil && v.m.ext != nil && v.m.ext.amp != nil {
		v.dynamicAmp(p, t)
	}
	mod := v.modLevel(t)
	if v.egs != nil {
		v.egTick(t)
	}
	if w := v.m; w != nil && w.live {
		w.volEnv, w.modEnv = v.volLevel(t), mod
	}
	if w := v.m; w != nil && w.lfos != nil {
		w.lfos.t = t
	}
	m := v.evalMods(p)
	if v.eq != nil {
		v.eq.eval(v.m)
	}
	ml := v.modLFO(t, m)

	g := v.volGain(t) * v.velGain
	// Channel volume and expression: SF2 8.4.5 and 8.4.6.
	g *= v.chanGainOf(p)
	lfoVol := r.ModLFOToVolume
	if m != nil {
		lfoVol += m[ModDestModLFOToVolume]
		if m[ModDestAttenuation] != 0 {
			g *= attenGain(r, m[ModDestAttenuation], v.velAtten+gainToAtten(v.chanGainOf(p)))
		}
	}
	if lfoVol != 0 {
		g *= math.Exp(lfoVol * ml * ln10over20)
	}
	// Constant power pan. CC 10 is added to the region pan, clamped, over
	// the full width: see panOfCC.
	panAdd := 0.0
	if m != nil {
		panAdd = m[ModDestPan]
	}
	if v.panCC != int(p.pan) || v.panAdd != panAdd {
		pan := r.Pan + panAdd + panOfCC(p.pan)
		pan = math.Min(math.Max(pan, -1), 1)
		v.panR, v.panL = math.Sincos((pan + 1) * math.Pi / 4)
		if v.paired {
			// A stereo pair voice mixes into both channels by its spread
			// (see wavetable_stereo.go), and the pan is a balance.
			v.panL *= (1 - v.spread) / 2
			v.panR *= (1 + v.spread) / 2
		}
		v.panCC, v.panAdd = int(p.pan), panAdd
	}

	envPitch, lfoPitch, vibDepth := r.ModEnvToPitch, r.ModLFOToPitch, r.VibLFOToPitch
	if m != nil {
		envPitch += m[ModDestModEnvToPitch]
		lfoPitch += m[ModDestModLFOToPitch]
		vibDepth += m[ModDestVibLFOToPitch]
	}
	cents := v.keyCents + (p.bend+p.tuning)*100 + mod*envPitch + ml*lfoPitch
	if m != nil {
		cents += m[ModDestPitch]
	}
	depth := vibDepth
	if !r.NoDefaultModWheel {
		depth += wtModWheelCents * float64(p.modulation) / 127
	}
	if depth != 0 || (m != nil && v.m.vibRead) {
		vib := v.vibLFO(t, m)
		cents += vib * depth
		if m != nil && v.m.live {
			v.m.vibLFO = vib
		}
	}
	if m != nil && v.m.live {
		v.m.modLFO = ml
	}

	var tg wtTarget
	tg.gl, tg.gr = float32(g*v.panL), float32(g*v.panR)
	rs, cs := wtSends(r, p, v.reverbMod, v.chorusMod)
	tg.rs, tg.cs = float32(rs), float32(cs)
	if math.IsNaN(cents) {
		cents = 0
	}
	cents = math.Min(math.Max(cents, -wtMaxPitchCents), wtMaxPitchCents)
	tg.inc = math.Min(v.sampRatio*v.pitchRatio(cents), float64(max(v.dataEnd, 1)))
	if v.f2 != nil {
		v.f2.eval(v)
	}
	if v.f2 != nil && v.f2.f1Off {
		tg.coef = wtIdentity
	} else if v.filtering {
		envFilter, lfoFilter, q := r.ModEnvToFilter, r.ModLFOToFilter, v.filterQ
		fc := v.baseCents + v.velCutoff
		if m != nil {
			envFilter += m[ModDestModEnvToFilter]
			lfoFilter += m[ModDestModLFOToFilter]
			fc += m[ModDestFilterCutoff]
			if v.m.qMod {
				q = wtModQ(r, m[ModDestFilterQ])
			}
		}
		fc += mod * envFilter
		fc += ml * lfoFilter
		tg.coef = v.lowpassOf(fc, q)
	}
	return tg
}

// lowpass returns the biquad coefficients b0, b1, b2, a1 and a2 (a0 is 1)
// of a 2-pole lowpass at hz. qq is the quality factor: 1/sqrt(2) is a
// Butterworth response, without peak, and the gain at the cutoff is qq.
func lowpass(hz, qq, rate float64) [5]float64 {
	w := 2 * math.Pi * hz / rate
	sin, cos := math.Sincos(w)
	alpha := sin / (2 * qq)
	a0 := 1 + alpha
	b := (1 - cos) / 2 / a0
	return [5]float64{b, 2 * b, b, -2 * cos / a0, (1 - alpha) / a0}
}

// setTargets sets the ramps toward the state a control period after age.
func (v *wtVoice) setTargets(p *channelParams, age int64) {
	t := v.eval(p, float64(age+wtControl)/v.rate)
	v.commitMods()
	if v.eq != nil {
		v.eq.setTargets()
	}
	const inv = 1.0 / wtControl
	v.tgt = max(t.gl, t.gr)
	v.dgl = (t.gl - v.gl) * inv
	v.dgr = (t.gr - v.gr) * inv
	// A send ramping down to zero ends within float rounding of it; snap
	// so that the voice stops feeding the effects.
	if t.rs == 0 && v.rs < 1e-6 && v.rs > -1e-6 {
		v.rs = 0
	}
	if t.cs == 0 && v.cs < 1e-6 && v.cs > -1e-6 {
		v.cs = 0
	}
	v.drs = (t.rs - v.rs) * inv
	v.dcs = (t.cs - v.cs) * inv
	v.dinc = (t.inc - v.inc) * inv
	if v.filtering {
		for i := range v.coef {
			v.dcoef[i] = (t.coef[i] - v.coef[i]) * inv
		}
		if v.f2 != nil {
			v.f2.targets()
		}
	}
}

// tick runs at the control rate. It reports false when the voice is finished.
func (v *wtVoice) tick(p *channelParams, pos int64) bool {
	age := pos - v.startPos
	t := float64(age) / v.rate
	if v.amp != nil {
		if v.amp.ampDone(t) {
			return false
		}
	} else if v.volGain(t) == 0 && (!v.keyed || t >= v.volDecayDone) {
		return false
	}
	v.setTargets(p, age)
	return true
}

// at reads a frame for the interpolator at the loop edge or the sample end.
func (v *wtVoice) at(i int) float32 {
	if i < 0 {
		i = 0
	}
	if v.looping && i >= int(v.loopEnd) {
		i = int(v.loopStart) + (i-int(v.loopEnd))%v.loopLen
	} else if i >= int(v.end) || i >= v.dataEnd {
		return 0
	}
	return v.data[i]
}

// sending reports whether the voice writes to the effect buses in its next
// render: a send is not zero, or ramps away from zero.
func (v *wtVoice) sending() bool {
	return v.rs != 0 || v.cs != 0 || v.drs != 0 || v.dcs != 0
}

// render adds the next len(left) frames. It reports false at the end of the
// sample. A sending voice also adds its mono post-pan level, (gl+gr)/2,
// times the sends to rev and cho.
func (v *wtVoice) render(left, right, rev, cho []float32) bool {
	if v.eq != nil {
		return v.renderEQ(left, right, rev, cho)
	}
	if !v.filtering {
		return v.renderDry(left, right, rev, cho)
	}
	if v.f2 != nil || v.f1x != nil {
		return v.renderF2(left, right, rev, cho)
	}
	right = right[:len(left)]
	wet := v.sending()
	if wet {
		rev, cho = rev[:len(left)], cho[:len(left)]
	}
	rs, cs, drs, dcs := v.rs, v.cs, v.drs, v.dcs
	data := v.data
	phase, inc, dinc := v.phase, v.inc, v.dinc
	gl, gr, dgl, dgr := v.gl, v.gr, v.dgl, v.dgr
	z1, z2 := v.z1, v.z2
	c0, c1, c2, c3, c4 := v.coef[0], v.coef[1], v.coef[2], v.coef[3], v.coef[4]
	d0, d1, d2, d3, d4 := v.dcoef[0], v.dcoef[1], v.dcoef[2], v.dcoef[3], v.dcoef[4]
	filtering, looping := v.filtering, v.looping
	loopEnd, loopLen, end, safeEnd := v.loopEnd, float64(v.loopLen), v.end, v.safeEnd
	for i := range left {
		ip := int(phase)
		f := float32(phase - float64(ip))
		var y0, y1, y2, y3 float32
		if ip >= 1 && ip+2 < safeEnd {
			w := data[ip-1 : ip+3 : ip+3]
			y0, y1, y2, y3 = w[0], w[1], w[2], w[3]
		} else {
			y0, y1, y2, y3 = v.at(ip-1), v.at(ip), v.at(ip+1), v.at(ip+2)
		}
		// Catmull-Rom cubic between y1 and y2.
		s := y1 + 0.5*f*(y2-y0+f*(2*y0-5*y1+4*y2-y3+f*(3*(y1-y2)+y3-y0)))
		if filtering {
			x := float64(s)
			y := c0*x + z1
			z1 = c1*x - c3*y + z2
			z2 = c2*x - c4*y
			s = float32(y)
			c0 += d0
			c1 += d1
			c2 += d2
			c3 += d3
			c4 += d4
		}
		// The float32 conversions keep the products from fusing with the
		// sums. Whether the compiler fuses them depends on the loop, so
		// without them render and renderPair round differently on amd64 v3.
		left[i] += float32(gl * s)
		right[i] += float32(gr * s)
		if wet {
			m := 0.5 * (gl + gr) * s
			rev[i] += float32(m * rs)
			cho[i] += float32(m * cs)
			rs += drs
			cs += dcs
		}
		gl += dgl
		gr += dgr
		phase += inc
		inc += dinc
		if looping {
			if phase >= loopEnd+loopLen {
				phase = loopEnd - loopLen + math.Mod(phase-loopEnd, loopLen)
			}
			if phase >= loopEnd {
				phase -= loopLen
			}
		} else if phase >= end {
			return false
		}
	}
	v.phase, v.inc = phase, inc
	v.gl, v.gr = gl, gr
	v.rs, v.cs = rs, cs
	v.z1, v.z2 = z1, z2
	v.coef = [5]float64{c0, c1, c2, c3, c4}
	return true
}

// renderDry is render for a voice without a filter. It is the same loop
// without the filter state, which on amd64 would not fit in the 16 vector
// registers and spill on every frame.
func (v *wtVoice) renderDry(left, right, rev, cho []float32) bool {
	right = right[:len(left)]
	wet := v.sending()
	if wet {
		rev, cho = rev[:len(left)], cho[:len(left)]
	}
	rs, cs, drs, dcs := v.rs, v.cs, v.drs, v.dcs
	data := v.data
	phase, inc, dinc := v.phase, v.inc, v.dinc
	gl, gr, dgl, dgr := v.gl, v.gr, v.dgl, v.dgr
	looping := v.looping
	loopEnd, loopLen, end, safeEnd := v.loopEnd, float64(v.loopLen), v.end, v.safeEnd
	for i := range left {
		ip := int(phase)
		f := float32(phase - float64(ip))
		var y0, y1, y2, y3 float32
		if ip >= 1 && ip+2 < safeEnd {
			w := data[ip-1 : ip+3 : ip+3]
			y0, y1, y2, y3 = w[0], w[1], w[2], w[3]
		} else {
			y0, y1, y2, y3 = v.at(ip-1), v.at(ip), v.at(ip+1), v.at(ip+2)
		}
		// Catmull-Rom cubic between y1 and y2.
		s := y1 + 0.5*f*(y2-y0+f*(2*y0-5*y1+4*y2-y3+f*(3*(y1-y2)+y3-y0)))
		// The float32 conversions keep the products from fusing with the
		// sums. Whether the compiler fuses them depends on the loop, so
		// without them render and renderPair round differently on amd64 v3.
		left[i] += float32(gl * s)
		right[i] += float32(gr * s)
		if wet {
			m := 0.5 * (gl + gr) * s
			rev[i] += float32(m * rs)
			cho[i] += float32(m * cs)
			rs += drs
			cs += dcs
		}
		gl += dgl
		gr += dgr
		phase += inc
		inc += dinc
		if looping {
			if phase >= loopEnd+loopLen {
				phase = loopEnd - loopLen + math.Mod(phase-loopEnd, loopLen)
			}
			if phase >= loopEnd {
				phase -= loopLen
			}
		} else if phase >= end {
			return false
		}
	}
	v.phase, v.inc = phase, inc
	v.gl, v.gr = gl, gr
	v.rs, v.cs = rs, cs
	return true
}

// panOfCC returns the pan, -1 to 1, that CC 10 adds to a voice: -1 at 0,
// 0 at 64 and 1 at 127, linear on each side.
//
// [W] The SoundFont 2.04 default modulator (section 8.4.6) taken literally,
// amount 1000 against a pan generator of plus and minus 500, reaches the
// sides at 32 and 96. The references pan over the full range instead, and
// every bank format follows them. Measured R-L at CC 10 = 96: Apple 7.8 dB,
// FluidSynth 7.7, SpessaSynth 7.8, TiMidity 9.5, TSF 4.8 (SF2 weight 6, DLS
// weight 4); at CC 10 = 16, L-R: Apple 14.5 dB, FluidSynth 14.0, SpessaSynth
// 14.0. FluidSynth and SpessaSynth leave CC 10 = 1 about 38 dB off hard left
// and Apple and TiMidity hard left, so only 0 is hard left here. The DLS
// Level 2 default connection of 50.8% (Table 6) is the same curve on the
// right side.
func panOfCC(cc uint8) float64 {
	d := float64(int(cc&127) - 64)
	if d > 0 {
		return d / 63
	}
	return d / 64
}
