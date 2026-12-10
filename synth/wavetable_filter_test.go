package synth

import (
	"math"
	"math/cmplx"
	"testing"

	"github.com/BeatGlow/audio/synth/midi"
)

// filterGains plays a sine of 441 Hz and one of 4410 Hz through the region
// (its sample is set here) and returns the gain of each against the same
// region without filters.
func filterGains(t *testing.T, r Region) (low, high float64) {
	t.Helper()
	level := func(sample int, r Region) float64 {
		r.Sample = sample
		return modLevelOf(t, modTable(r), 127, nil)
	}
	dry := r
	dry.FilterCutoff, dry.FilterType, dry.FilterQ, dry.Filter2 = 0, FilterLowpass, 0, RegionFilter{}
	dry.Modulators = nil
	return level(wtSine441, r) / level(wtSine441, dry), level(wtSine4410, r) / level(wtSine4410, dry)
}

func filterRegion(typ FilterType, hz float64) Region {
	r := wtTestRegion(wtSine441)
	r.FilterType, r.FilterCutoff = typ, hz
	r.NoDefaultVelocityFilter = true
	return r
}

// filterWithin fails when got is not want within 5 percent, or 0.02 for a
// want of 0.
func filterWithin(t *testing.T, what string, got, want float64) {
	t.Helper()
	tol := 0.05 * want
	if want == 0 {
		tol = 0.02
	}
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.4f, want %.4f within %.4f", what, got, want, tol)
	}
}

func TestWavetableFilterTypes(t *testing.T) {
	// Cutoff 1500 Hz puts the 441 Hz sine 1.7 octaves below and the 4410 Hz
	// sine 1.6 octaves above. The wanted gains are the RBJ Audio EQ
	// Cookbook responses at 44.1 kHz with Q = 0.7071, evaluated from the
	// cookbook formulas (not from the engine), within 5 percent: lowpass
	// 0.9963 and 0.1083, highpass 0.0855 and 0.9941, bandpass of constant 0
	// dB peak gain (the cookbook BPF with b0 = alpha) 0.4128 and 0.4641. The
	// constant skirt bandpass (b0 = Q alpha) would give 0.292 and 0.328 and
	// fail. The notch at 441 Hz is 0 there and 0.9906
	// at 4410 Hz, and at 15 kHz it is 0.9997 and 0.9677. The one pole
	// filters are the impulse invariant forms with p = exp(-2 pi f0/rate):
	// lowpass 0.9596 and 0.3274, highpass 0.2831 and 0.9503 (the analog
	// one pole values 0.959/0.322 and 0.282/0.947 are within the 5 percent).
	for _, tc := range []struct {
		name      string
		typ       FilterType
		cutoff    float64
		low, high float64
	}{
		{"lowpass", FilterLowpass, 1500, 0.9963, 0.1083},
		{"highpass", FilterHighpass, 1500, 0.0855, 0.9941},
		{"bandpass", FilterBandpass, 1500, 0.4128, 0.4641},
		{"notch at the low sine", FilterNotch, 441, 0, 0.9906},
		{"notch above both", FilterNotch, 15000, 0.9997, 0.9677},
		{"one pole lowpass", FilterLowpass1, 1500, 0.9596, 0.3274},
		{"one pole highpass", FilterHighpass1, 1500, 0.2831, 0.9503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			low, high := filterGains(t, filterRegion(tc.typ, tc.cutoff))
			filterWithin(t, "gain at 441 Hz", low, tc.low)
			filterWithin(t, "gain at 4410 Hz", high, tc.high)
		})
	}
}

func TestWavetableFilterResonancePeaks(t *testing.T) {
	// 12 dB of FilterResonanceSFZ resonance at the cutoff: with the cutoff
	// on the 4410 Hz sine, the lowpass and highpass gain there is
	// 10^(12/20) = 3.98 times the response without resonance (|H(f0)| = Q,
	// and Q rises by 12 dB). The bandpass is not run here: its peak gain is
	// 1 whatever the Q.
	for _, typ := range []FilterType{FilterLowpass, FilterHighpass} {
		flat := filterRegion(typ, 4410)
		flat.FilterResonance = FilterResonanceSFZ
		peak := flat
		peak.FilterQ = 12
		_, f := filterGains(t, flat)
		_, p := filterGains(t, peak)
		near(t, "gain ratio", p/f, math.Pow(10, 12.0/20), 0.15)
	}
}

// biquadGain is |H(e^jw)| at f Hz of the coefficients b0, b1, b2, a1 and a2
// (a0 is 1), from the transfer function itself.
func biquadGain(c [5]float64, f, rate float64) float64 {
	z := cmplx.Exp(complex(0, -2*math.Pi*f/rate))
	num := complex(c[0], 0) + complex(c[1], 0)*z + complex(c[2], 0)*z*z
	den := 1 + complex(c[3], 0)*z + complex(c[4], 0)*z*z
	return cmplx.Abs(num / den)
}

// The expected values are the RBJ Audio EQ Cookbook lowpass
// H(s) = 1/(s^2 + s/Q + 1) with the bilinear transform at the cutoff
// f0, evaluated independently: |H(0)| = 1, |H(f0)| = Q (the analog response
// at s = j is Q), |H(Nyquist)| = 0 (the transform maps infinity to
// Nyquist), and for f0 = 1500 Hz, Q = 0.7071 at 44.1 kHz the gains at
// 441 and 4410 Hz are 0.9963 and 0.1083 (computed from the cookbook
// formulas). A wrong cutoff or Q, or a swapped sine and cosine, moves these
// by far more than the tolerances.
func TestFilterCoefsLowpassCookbook(t *testing.T) {
	const rate = 44100
	for _, hz := range []float64{100, 1500, 15000} {
		for _, q := range []float64{0.7071, 3} {
			c := filterCoefs(FilterLowpass, hz, q, rate)
			near(t, "gain at 0 Hz", biquadGain(c, 0, rate), 1, 1e-9)
			near(t, "gain at f0", biquadGain(c, hz, rate), q, 1e-6)
			near(t, "gain at Nyquist", biquadGain(c, rate/2, rate), 0, 1e-9)
		}
	}
	c := filterCoefs(FilterLowpass, 1500, 0.7071, rate)
	near(t, "gain at 441 Hz", biquadGain(c, 441, rate), 0.9963, 0.0005)
	near(t, "gain at 4410 Hz", biquadGain(c, 4410, rate), 0.1083, 0.0005)
}

func TestWavetableSecondFilter(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		r := wtTestRegion(wtSine441)
		r.Filter2 = RegionFilter{Cutoff: 1500}
		low, high := filterGains(t, r)
		// The cookbook lowpass at 1500 Hz, Q 0.7071: 0.9963 and 0.1083.
		filterWithin(t, "gain at 441 Hz", low, 0.9963)
		filterWithin(t, "gain at 4410 Hz", high, 0.1083)
	})
	// A voice with EQ bands renders on the EQ path, which must still run the
	// second filter. The dry reference keeps the band, so the ratio is the
	// filter alone.
	t.Run("with an EQ band", func(t *testing.T) {
		r := wtTestRegion(wtSine441)
		r.Filter2 = RegionFilter{Cutoff: 1500}
		r.EQ = []RegionEQ{{Frequency: 12000, Bandwidth: 1, Gain: -6}}
		low, high := filterGains(t, r)
		// The cookbook lowpass at 1500 Hz, Q 0.7071: 0.9963 and 0.1083.
		filterWithin(t, "gain at 441 Hz", low, 0.9963)
		filterWithin(t, "gain at 4410 Hz", high, 0.1083)
	})
	t.Run("off at cutoff 0", func(t *testing.T) {
		r := wtTestRegion(wtSine441)
		r.Filter2 = RegionFilter{Type: FilterHighpass, Cutoff: 0}
		low, high := filterGains(t, r)
		near(t, "gain at 441 Hz", low, 1, 1e-6)
		near(t, "gain at 4410 Hz", high, 1, 1e-6)
	})
	t.Run("after the first", func(t *testing.T) {
		// Lowpass then highpass at the same cutoff: both sines lose.
		r := filterRegion(FilterLowpass, 1500)
		r.Filter2 = RegionFilter{Type: FilterHighpass, Cutoff: 1500}
		low, high := filterGains(t, r)
		if low > 0.15 || high > 0.25 {
			t.Errorf("gains = %.3f and %.3f, want both cut", low, high)
		}
		// Two lowpasses in series cut the high sine twice.
		r = filterRegion(FilterLowpass, 1500)
		single := r
		r.Filter2 = RegionFilter{Cutoff: 1500}
		_, one := filterGains(t, single)
		_, two := filterGains(t, r)
		near(t, "series gain", two, one*one, 0.01)
	})
	t.Run("controller moves the cutoff", func(t *testing.T) {
		r := wtTestRegion(wtSine4410)
		r.Filter2 = RegionFilter{Cutoff: 500}
		// CC 20 raises the cutoff by 4 octaves, to 8 kHz.
		r.Modulators = []Modulator{{Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestFilter2Cutoff, Amount: 4800}}
		m := newModRig(t, modTable(r))
		m.send(midi.NewNoteOn(0, 69, 127))
		m.read(2000)
		l, rr := m.read(4000)
		closed := modBlockRMS(l, rr)
		m.send(midi.NewControlChange(0, 20, 127))
		m.read(2000)
		l, rr = m.read(4000)
		open := modBlockRMS(l, rr)
		if open < 10*closed {
			t.Errorf("level open %.4f, closed %.4f, want open at least 10 times closed", open, closed)
		}
	})
	t.Run("resonance modulator", func(t *testing.T) {
		r := wtTestRegion(wtSine4410)
		r.Filter2 = RegionFilter{Cutoff: 4410}
		r.FilterResonance = FilterResonanceSFZ
		r.Modulators = []Modulator{{Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestFilter2Q, Amount: 12}}
		m := newModRig(t, modTable(r))
		m.send(midi.NewNoteOn(0, 69, 127))
		m.read(2000)
		l, rr := m.read(4000)
		flat := modBlockRMS(l, rr)
		m.send(midi.NewControlChange(0, 20, 127))
		m.read(2000)
		l, rr = m.read(4000)
		near(t, "gain ratio", modBlockRMS(l, rr)/flat, math.Pow(10, 12.0/20), 0.15)
	})
	t.Run("velocity modulator is summed once", func(t *testing.T) {
		r := wtTestRegion(wtSine4410)
		r.Filter2 = RegionFilter{Cutoff: 500}
		r.NoDefaultVelocity = true
		r.Modulators = []Modulator{{Source: ModInput{Source: ModSourceVelocity}, Dest: ModDestFilter2Cutoff, Amount: 4800}}
		dry := r
		dry.Filter2, dry.Modulators = RegionFilter{}, nil
		lo := modLevelOf(t, modTable(r), 10, nil) / modLevelOf(t, modTable(dry), 10, nil)
		// Velocity 10 of 127 adds 4800*10/127 = 378 cents to 500 Hz, to 622
		// Hz, where the cookbook lowpass (Q 0.7071) passes 4410 Hz at 0.0186.
		// A modulator summed twice moves 756 cents to 773 Hz, gain 0.0288,
		// which is outside 10 percent of 0.0185.
		near(t, "gain at velocity 10", lo, 0.0185, 0.0185*0.10)
	})
}

func TestWavetableSecondFilterPairing(t *testing.T) {
	// A voice with a second filter never goes through the paired render,
	// and the voices around it still sound as without it.
	render := func(paired bool) []float32 {
		a := wtTestRegion(wtSine441)
		a.FilterCutoff, a.FilterQ = 3000, 6
		b := a
		b.KeyLo = 60
		b.Filter2 = RegionFilter{Type: FilterBandpass, Cutoff: 900, Q: 4}
		e := wtTestEngine(wtTestTable(wtTestPreset(a, b)))
		e.pairFilters = paired
		for i := range 7 {
			e.noteOn(uint8(i), uint8(55+3*i), 100)
		}
		l, _ := wtRender(e, 3000)
		return l
	}
	a, b := render(false), render(true)
	for i := range a {
		if math.Float32bits(a[i]) != math.Float32bits(b[i]) {
			t.Fatalf("frame %d: single %v, paired %v", i, a[i], b[i])
		}
	}
}

func TestWavetableFilter2RenderDoesNotAllocate(t *testing.T) {
	r := filterRegion(FilterHighpass, 800)
	r.Filter2 = RegionFilter{Type: FilterNotch, Cutoff: 2000}
	r.Modulators = []Modulator{{Source: ModInput{Source: ModSourceCC, CC: 1}, Dest: ModDestFilter2Cutoff, Amount: 600}}
	e := wtTestEngine(modTable(r))
	e.noteOn(0, 60, 100)
	wtRender(e, 512)
	l, rr := make([]float32, 512), make([]float32, 512)
	if n := testing.AllocsPerRun(20, func() { e.render(l, rr) }); n != 0 {
		t.Errorf("render allocates %v times", n)
	}
}

func BenchmarkWavetableRenderFilters(b *testing.B) {
	for _, tc := range []struct {
		name string
		typ  FilterType
		f2   RegionFilter
	}{
		{"lowpass", FilterLowpass, RegionFilter{}},
		{"highpass", FilterHighpass, RegionFilter{}},
		{"lowpass1", FilterLowpass1, RegionFilter{}},
		{"lowpass and second filter", FilterLowpass, RegionFilter{Type: FilterHighpass, Cutoff: 200}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			r := wtTestRegion(wtSine441)
			r.FilterCutoff, r.FilterQ, r.FilterType, r.Filter2 = 3000, 3, tc.typ, tc.f2
			r.VolumeEnvelope = DAHDSR{Attack: 0.01, Sustain: 3, Release: 0.3}
			e := wtTestEngine(modTable(r))
			for i := range 32 {
				e.noteOn(uint8(i%16), uint8(40+i), 100)
			}
			const block = 512
			l, rr := make([]float32, block), make([]float32, block)
			e.render(l, rr)
			b.ReportAllocs()
			for b.Loop() {
				e.render(l, rr)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*block), "ns/frame")
		})
	}
}
