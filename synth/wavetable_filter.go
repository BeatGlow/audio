package synth

import "math"

// filterCoefs returns the biquad coefficients b0, b1, b2, a1 and a2 (a0 is
// 1) of a filter of type typ at hz, for the quality factor qq and the output
// rate. The coefficients drive the transposed direct form II of render:
//
//	y = b0 x + z1; z1 = b1 x - a1 y + z2; z2 = b2 x - a2 y
//
// A one pole filter has b2 and a2 at 0 and ignores qq. The lowpass is
// [lowpass] exactly; the highpass, bandpass and notch are the biquads of
// the RBJ "Audio EQ Cookbook" (Robert Bristow-Johnson), with the bandpass
// of constant 0 dB peak gain. The one pole filters are the impulse
// invariant forms with the pole p = exp(-2 pi hz / rate): the lowpass
// (1-p) / (1 - p z^-1) and the highpass (1+p)/2 (1 - z^-1) / (1 - p z^-1).
func filterCoefs(typ FilterType, hz, qq, rate float64) [5]float64 {
	switch typ {
	case FilterLowpass1, FilterHighpass1:
		p := math.Exp(-2 * math.Pi * hz / rate)
		if typ == FilterLowpass1 {
			return [5]float64{1 - p, 0, 0, -p, 0}
		}
		b := (1 + p) / 2
		return [5]float64{b, -b, 0, -p, 0}
	case FilterHighpass, FilterBandpass, FilterNotch:
		w := 2 * math.Pi * hz / rate
		sin, cos := math.Sincos(w)
		alpha := sin / (2 * qq)
		a0 := 1 + alpha
		a1, a2 := -2*cos/a0, (1-alpha)/a0
		switch typ {
		case FilterHighpass:
			b := (1 + cos) / 2 / a0
			return [5]float64{b, -2 * b, b, a1, a2}
		case FilterBandpass:
			b := alpha / a0
			return [5]float64{b, 0, -b, a1, a2}
		}
		return [5]float64{1 / a0, a1, 1 / a0, a1, a2}
	}
	return lowpass(hz, qq, rate)
}

// resonance is the quality factor and the output gain of a two pole
// filter for the resonance db, clamped to 0 to 96 dB, as mode says.
func resonance(mode FilterResonance, db float64) (qq, gain float64) {
	db = math.Min(math.Max(db, 0), 96)
	if mode == FilterResonanceSFZ {
		return math.Exp(db * ln10over20), 1
	}
	if db == 0 {
		return math.Sqrt2 / 2, 1
	}
	return math.Exp(db * ln10over20), math.Exp(-db / 2 * ln10over20)
}

// resonantCoefs is filterCoefs for the resonance db in dB, with the output
// gain of the mode applied to the feedforward coefficients.
func resonantCoefs(mode FilterResonance, typ FilterType, hz, db, rate float64) [5]float64 {
	qq, g := resonance(mode, db)
	c := filterCoefs(typ, hz, qq, rate)
	if g != 1 && typ != FilterLowpass1 && typ != FilterHighpass1 {
		c[0], c[1], c[2] = c[0]*g, c[1]*g, c[2]*g
	}
	return c
}

// filterHz is the cutoff in absolute cents as Hz, limited to 20 Hz and 0.45
// of the rate.
func filterHz(fc, rate float64) float64 {
	hz := absCentsBase * centsToRatio(fc)
	if lim := 0.45 * rate; hz > lim {
		hz = lim
	}
	return math.Max(hz, 20)
}

// wtFilter2 is the second filter of a voice, Region.Filter2, which runs
// after the first one. It has its own coefficient ramp and state.
type wtFilter2 struct {
	typ  FilterType
	base float64 // cutoff in absolute cents.
	q    float64 // Region.Filter2.Q in dB.
	// f1Off is set when the first filter has nothing to do, so that it
	// passes the signal as it is.
	f1Off bool

	coef, dcoef, tcoef [5]float64
	z1, z2             float64
	// x holds the z1, z2 of the copies after the first one
	// (RegionFilter.Stages).
	x [][2]float64

	ok     bool
	fc, db float64 // the inputs of the cached coefficients.
	cached [5]float64
}

// wtIdentity are the coefficients of a filter that passes its input.
var wtIdentity = [5]float64{1, 0, 0, 0, 0}

// initFilter2 sets up the second filter of r, which has a cutoff. f1 tells
// whether the first one runs.
func (v *wtVoice) initFilter2(r *Region, f1 bool) {
	f := &r.Filter2
	v.f2 = &wtFilter2{
		typ: f.Type, base: 1200 * math.Log2(f.Cutoff/absCentsBase), q: f.Q, f1Off: !f1,
	}
	if f.Stages > 1 {
		v.f2.x = make([][2]float64, f.Stages-1)
	}
	v.filtering = true
}

// eval sets tcoef for the modulated cutoff and resonance of this tick.
func (f *wtFilter2) eval(v *wtVoice) {
	fc, db := f.base, f.q
	if w := v.m; w != nil {
		fc += w.f2Cut
		db += w.f2Q
	}
	if !f.ok || f.fc != fc || f.db != db {
		f.cached = resonantCoefs(v.r.FilterResonance, f.typ, filterHz(fc, v.rate), db, v.rate)
		f.fc, f.db, f.ok = fc, db, true
	}
	f.tcoef = f.cached
}

// targets sets the coefficient ramps toward tcoef.
func (f *wtFilter2) targets() {
	const inv = 1.0 / wtControl
	for i := range f.coef {
		f.dcoef[i] = (f.tcoef[i] - f.coef[i]) * inv
	}
}

// renderF2 is render for a voice with a second filter or more than one
// stage of a filter. It interpolates a control period, runs the filters
// over it and mixes it, as renderPair does for one voice, and gives the
// same output as render for one stage of the first filter.
func (v *wtVoice) renderF2(left, right, rev, cho []float32) bool {
	var buf [wtControl]float32
	n := len(left)
	got := v.gen(buf[:n])
	out := buf[:got]
	v.filters(out)
	v.mix(out, left, right, rev, cho)
	return got == n
}

// filters runs the stages of the first filter and of the second, if any,
// over out. Every stage of a filter has the coefficient ramp of the first.
func (v *wtVoice) filters(out []float32) {
	c := v.coef
	v.biquad(out)
	if v.f1x != nil {
		end, z1, z2 := v.coef, v.z1, v.z2
		for i := range v.f1x {
			v.coef, v.z1, v.z2 = c, v.f1x[i][0], v.f1x[i][1]
			v.biquad(out)
			v.f1x[i] = [2]float64{v.z1, v.z2}
		}
		v.coef, v.z1, v.z2 = end, z1, z2
	}
	if f := v.f2; f != nil {
		c := f.coef
		f.biquad(out)
		if f.x != nil {
			end, z1, z2 := f.coef, f.z1, f.z2
			for i := range f.x {
				f.coef, f.z1, f.z2 = c, f.x[i][0], f.x[i][1]
				f.biquad(out)
				f.x[i] = [2]float64{f.z1, f.z2}
			}
			f.coef, f.z1, f.z2 = end, z1, z2
		}
	}
}

// biquad filters out in place with the ramping coefficients of f.
func (f *wtFilter2) biquad(out []float32) {
	c0, c1, c2, c3, c4 := f.coef[0], f.coef[1], f.coef[2], f.coef[3], f.coef[4]
	d0, d1, d2, d3, d4 := f.dcoef[0], f.dcoef[1], f.dcoef[2], f.dcoef[3], f.dcoef[4]
	z1, z2 := f.z1, f.z2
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
	f.coef = [5]float64{c0, c1, c2, c3, c4}
	f.z1, f.z2 = z1, z2
}

// addFilter2 registers a modulator of ModDestFilter2Cutoff or
// ModDestFilter2Q. One with only a velocity or key input is summed once.
func (w *wtMods) addFilter2(m *Modulator, p *channelParams) {
	if wtStaticSource(m.Source.Source) && wtStaticSource(m.AmountSource.Source) {
		o := w.output(m, nil, p)
		if m.Dest == ModDestFilter2Cutoff {
			w.f2CutS += o
		} else {
			w.f2QS += o
		}
		return
	}
	w.f2 = append(w.f2, m)
}

// addF2 adds o to the sum of the destination of m.
func (w *wtMods) addF2(m *Modulator, o float64) {
	if m.Dest == ModDestFilter2Cutoff {
		w.f2Cut += o
	} else {
		w.f2Q += o
	}
}
