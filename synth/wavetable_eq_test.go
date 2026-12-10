package synth

import (
	"math"
	"math/cmplx"
	"math/rand"
	"testing"
)

const (
	eqLoop  = 2000 // frames of the looped noise: the output repeats every eqLoop frames.
	eqBin1k = 45   // 45 * 44100 / 2000 = 992 Hz.
)

// eqNoiseTable is a table of one white noise sample that loops over frames
// 1000 to 3000.
func eqNoiseTable(r Region) *Wavetable {
	rng := rand.New(rand.NewSource(7))
	d := make([]float32, 4000)
	for i := range d {
		d[i] = float32(rng.Float64()*2 - 1)
	}
	r.Sample = 0
	return &Wavetable{Name: "noise", Presets: []Preset{wtTestPreset(r)}, Samples: []SampleData{{Name: "noise", Data: d, RateHz: wtTestRate}}}
}

// eqSpectrum plays the region on the noise at its root key and returns the
// magnitude of the bins of one loop of the output, after the loop has wrapped.
func eqSpectrum(t testing.TB, r Region, setup func(*wtEngine)) []float64 {
	t.Helper()
	e := wtTestEngine(eqNoiseTable(r))
	if setup != nil {
		setup(e)
	}
	e.noteOn(0, 69, 127)
	l, rr := wtRender(e, 8000+eqLoop)
	win := make([]complex128, eqLoop)
	for i := range win {
		win[i] = complex(float64(l[8000+i]+rr[8000+i]), 0)
	}
	out := make([]float64, eqLoop/2)
	for k := range out {
		var s complex128
		for n, x := range win {
			s += x * cmplx.Exp(complex(0, -2*math.Pi*float64(k*n)/eqLoop))
		}
		out[k] = cmplx.Abs(s)
	}
	return out
}

func eqRegion(bands ...RegionEQ) Region {
	r := wtTestRegion(0)
	r.EQ = bands
	return r
}

// eqGainAt is the boost in dB of the EQ region against the same region
// without EQ, as the mean over the bins from..to.
func eqGainAt(t *testing.T, r Region, setup func(*wtEngine), from, to int) float64 {
	t.Helper()
	plain := r
	plain.EQ, plain.Modulators = nil, nil
	a, b := eqSpectrum(t, r, setup), eqSpectrum(t, plain, setup)
	var sa, sb float64
	for k := from; k < to; k++ {
		sa += a[k] * a[k]
		sb += b[k] * b[k]
	}
	return 10 * math.Log10(sa/sb)
}

func TestWavetableEQBandShapesSpectrum(t *testing.T) {
	for _, tc := range []struct {
		name     string
		band     RegionEQ
		from, to int
		want     float64 // dB
		tol      float64
	}{
		{"boost at the center", RegionEQ{Frequency: 1000, Bandwidth: 1, Gain: 12}, eqBin1k - 1, eqBin1k + 2, 12, 1},
		{"cut at the center", RegionEQ{Frequency: 1000, Bandwidth: 1, Gain: -12}, eqBin1k - 1, eqBin1k + 2, -12, 1},
		{"far above the band", RegionEQ{Frequency: 1000, Bandwidth: 1, Gain: 12}, 600, 900, 0, 0.5},
		{"far below the band", RegionEQ{Frequency: 1000, Bandwidth: 1, Gain: 12}, 2, 6, 0, 0.5},
		// RBJ Audio EQ Cookbook peakingEQ at 44.1 kHz, f0 = 1 kHz, BW = 1
		// octave, +12 dB, evaluated from the cookbook formulas: bins 87 to
		// 91 (1918 to 2007 Hz, about an octave up) are 2.77, 2.69, 2.62,
		// 2.55 and 2.48 dB, mean power 2.62 dB. A band of half the width
		// gives about 0.8 dB and one of twice the width 6.2 to 6.4 dB, both outside 0.3.
		{"an octave away is less than the center", RegionEQ{Frequency: 1000, Bandwidth: 1, Gain: 12}, 87, 92, 2.62, 0.3},
		{"gain 0 passes", RegionEQ{Frequency: 1000, Bandwidth: 1}, eqBin1k - 1, eqBin1k + 2, 0, 1e-6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := eqGainAt(t, eqRegion(tc.band), nil, tc.from, tc.to)
			near(t, "gain in dB", got, tc.want, tc.tol)
		})
	}
}

func TestWavetableEQBandwidthWidensTheBoost(t *testing.T) {
	// Two octaves above the center the wider band still boosts, the narrow one does not.
	at := func(bw float64) float64 {
		return eqGainAt(t, eqRegion(RegionEQ{Frequency: 1000, Bandwidth: bw, Gain: 12}), nil, 170, 190)
	}
	narrow, wide := at(0.25), at(4)
	if wide < narrow+3 {
		t.Errorf("gain two octaves up: bandwidth 4 gives %.2f dB, bandwidth 0.25 gives %.2f dB; want the wide one at least 3 dB more", wide, narrow)
	}
}

func TestWavetableEQChainsBands(t *testing.T) {
	r := eqRegion(RegionEQ{Frequency: 1000, Bandwidth: 1, Gain: 6}, RegionEQ{Frequency: 1000, Bandwidth: 1, Gain: 6})
	near(t, "two +6 dB bands", eqGainAt(t, r, nil, eqBin1k-1, eqBin1k+2), 12, 1)
}

func TestWavetableEQModulators(t *testing.T) {
	cc := func(n, v uint8) func(*wtEngine) {
		return func(e *wtEngine) { e.params[0].cc[n] = v }
	}
	ccIn := ModInput{Source: ModSourceCC, CC: 74}
	for _, tc := range []struct {
		name  string
		band  RegionEQ
		mods  []Modulator
		setup func(*wtEngine)
		want  float64
	}{
		{"gain from a controller at full", RegionEQ{Frequency: 1000, Bandwidth: 1},
			[]Modulator{{Source: ccIn, Dest: ModDestEQGain, Amount: 12}}, cc(74, 127), 12 * 127.0 / 128},
		{"gain from a controller at zero", RegionEQ{Frequency: 1000, Bandwidth: 1},
			[]Modulator{{Source: ccIn, Dest: ModDestEQGain, Amount: 12}}, cc(74, 0), 0},
		{"gain from the velocity", RegionEQ{Frequency: 1000, Bandwidth: 1},
			[]Modulator{{Source: ModInput{Source: ModSourceVelocity}, Dest: ModDestEQGain, Amount: 12}}, nil, 12 * 127.0 / 128},
		{"frequency moves the band onto the bins", RegionEQ{Frequency: 300, Bandwidth: 0.5, Gain: 12},
			[]Modulator{{Source: ccIn, Dest: ModDestEQFrequency, Amount: 700 * 128.0 / 127}}, cc(74, 127), 12},
		{"frequency off the bins", RegionEQ{Frequency: 300, Bandwidth: 0.5, Gain: 12},
			[]Modulator{{Source: ccIn, Dest: ModDestEQFrequency, Amount: 700 * 128.0 / 127}}, cc(74, 0), 0},
		{"bandwidth widens the band", RegionEQ{Frequency: 1000, Bandwidth: 0.001, Gain: 12},
			[]Modulator{{Source: ccIn, Dest: ModDestEQBandwidth, Amount: 1 * 128.0 / 127}}, cc(74, 127), 12},
		{"a band index past the chain is ignored", RegionEQ{Frequency: 1000, Bandwidth: 1},
			[]Modulator{{Source: ccIn, Dest: ModDestEQGain, DestIndex: 3, Amount: 12}}, cc(74, 127), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := eqRegion(tc.band)
			r.Modulators = tc.mods
			plain := r
			plain.EQ, plain.Modulators = nil, nil
			a, b := eqSpectrum(t, r, tc.setup), eqSpectrum(t, plain, tc.setup)
			got := 20 * math.Log10(a[eqBin1k]/b[eqBin1k])
			tol := 1.0
			if tc.want == 0 {
				tol = 0.5
			}
			near(t, "gain at 1 kHz in dB", got, tc.want, tol)
		})
	}
}

func TestWavetableEQFollowsLFO(t *testing.T) {
	// A square LFO at 2 Hz, 1 then 0, times an amount of 12 dB sweeps the
	// gain of a band at 0 dB between +12 and 0 dB, so the level around 1 kHz
	// differs by 12 dB. (An input read as (x+1)/2 would give 6 dB and fail
	// the 1.5 dB tolerance.)
	r := eqRegion(RegionEQ{Frequency: 1000, Bandwidth: 1, Gain: 0})
	r.LFOs = []RegionLFO{{Wave: LFOSquare, Frequency: 2}}
	r.Modulators = []Modulator{{Source: ModInput{Source: ModSourceLFO}, Dest: ModDestEQGain, Amount: 12}}
	e := wtTestEngine(eqNoiseTable(r))
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, 44100)
	// Square wave: 1 during the first quarter second (+12 dB) and 0 in
	// the second quarter second (0 dB). Both windows are three whole
	// loops of the noise, so the dry level is the same in both.
	hi := bandRMS(l[2000:8000], eqBin1k)
	lo := bandRMS(l[13000:19000], eqBin1k)
	near(t, "swing in dB", 20*math.Log10(hi/lo), 12, 1.5)
}

// bandRMS is the magnitude of the DFT of x at the frequency of bin k of a
// window of eqLoop frames, per frame.
func bandRMS(x []float32, k int) float64 {
	var s complex128
	for n, v := range x {
		s += complex(float64(v), 0) * cmplx.Exp(complex(0, -2*math.Pi*float64(k*n)/eqLoop))
	}
	return cmplx.Abs(s) / float64(len(x))
}

func TestEQBandCoefResponse(t *testing.T) {
	const rate = 48000
	resp := func(c [5]float64, hz float64) float64 {
		z := cmplx.Exp(complex(0, 2*math.Pi*hz/rate))
		zi := 1 / z
		num := complex(c[0], 0) + complex(c[1], 0)*zi + complex(c[2], 0)*zi*zi
		den := 1 + complex(c[3], 0)*zi + complex(c[4], 0)*zi*zi
		return 20 * math.Log10(cmplx.Abs(num/den))
	}
	c := eqBandCoef(2000, 1, 9, rate)
	near(t, "gain at the center", resp(c, 2000), 9, 1e-9)
	near(t, "gain at DC", resp(c, 1), 0, 0.01)
	near(t, "gain near Nyquist", resp(c, 23900), 0, 0.5)
	// The cookbook defines the bandwidth between the frequencies where the
	// gain is half the dB gain; for BW 1 those are f0 * 2^(+-1/2) apart.
	// The cookbook formulas at 48 kHz give 4.51 and 4.48 dB there (the
	// bilinear transform warps the edges slightly off 4.5); a bandwidth
	// taken as Q = 1 would give 5.86 and 5.83.
	near(t, "gain at the lower edge", resp(c, 2000/math.Sqrt2), 4.51, 0.1)
	near(t, "gain at the upper edge", resp(c, 2000*math.Sqrt2), 4.48, 0.1)
}

func TestWavetableEQCostsNothingWithoutGain(t *testing.T) {
	r := eqRegion(RegionEQ{Frequency: 1000, Bandwidth: 1})
	var v wtVoice
	v.start(&r, &SampleData{Data: make([]float32, 100), RateHz: wtTestRate}, 0, 69, 100, wtTestRate, 0, 1, &channelParams{volume: 127, expression: 127, pan: 64})
	if v.eq != nil {
		t.Error("a band with gain 0 and no modulator made an equalizer")
	}
	r.EQ[0].Gain = 6
	v.start(&r, &SampleData{Data: make([]float32, 100), RateHz: wtTestRate}, 0, 69, 100, wtTestRate, 0, 1, &channelParams{volume: 127, expression: 127, pan: 64})
	if v.eq == nil {
		t.Error("a band with gain 6 made no equalizer")
	}
}

func eqEngine(n int, eq bool) *wtEngine {
	r := wtTestRegion(wtSine441)
	r.FilterCutoff = 4000
	if eq {
		r.EQ = []RegionEQ{{Frequency: 100, Bandwidth: 1, Gain: 6}, {Frequency: 1000, Bandwidth: 1, Gain: -6}, {Frequency: 5000, Bandwidth: 2}}
		r.LFOs = []RegionLFO{{Wave: LFOSine, Frequency: 3}}
		r.Modulators = []Modulator{
			{Source: ModInput{Source: ModSourceLFO}, Dest: ModDestEQGain, DestIndex: 2, Amount: 6},
			{Source: ModInput{Source: ModSourceLFO}, Dest: ModDestEQFrequency, DestIndex: 1, Amount: 200},
		}
	}
	e := wtTestEngine(modTable(r))
	for k := 0; k < n; k++ {
		e.noteOn(0, uint8(40+k), 100)
	}
	return e
}

func TestWavetableEQDoesNotAllocate(t *testing.T) {
	e := eqEngine(16, true)
	l, r := make([]float32, 512), make([]float32, 512)
	e.render(l, r)
	if n := testing.AllocsPerRun(20, func() { e.render(l, r) }); n != 0 {
		t.Errorf("render allocates %v times per call, want 0", n)
	}
}

func BenchmarkWavetableRenderEQ(b *testing.B) {
	for _, tc := range []struct {
		name string
		eq   bool
	}{{"without", false}, {"with", true}} {
		b.Run(tc.name, func(b *testing.B) {
			e := eqEngine(32, tc.eq)
			l, r := make([]float32, 512), make([]float32, 512)
			b.ReportAllocs()
			for b.Loop() {
				e.render(l, r)
			}
		})
	}
}
