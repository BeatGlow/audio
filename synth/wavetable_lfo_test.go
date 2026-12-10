package synth

import (
	"math"
	"testing"
)

// lfoAt runs one LFO at a fixed frequency and returns its output at age t.
func lfoAt(l RegionLFO, t float64) float64 {
	var g wtLFOGen
	g.ph = wtWrap(l.Phase)
	return g.step(&l, l.Frequency, t)
}

func TestRegionLFOWaveforms(t *testing.T) {
	// One cycle at 1 Hz, sampled at phases 0, 0.1, 0.3, 0.6, 0.8 and 0.95.
	phases := []float64{0, 0.1, 0.3, 0.6, 0.8, 0.95}
	for _, tc := range []struct {
		name string
		wave LFOWave
		want []float64
	}{
		{"triangle", LFOTriangle, []float64{0, 0.4, 0.8, -0.4, -0.8, -0.2}},
		{"sine", LFOSine, []float64{0, math.Sin(0.2 * math.Pi), math.Sin(0.6 * math.Pi), math.Sin(1.2 * math.Pi), math.Sin(1.6 * math.Pi), math.Sin(1.9 * math.Pi)}},
		// The pulses and the square are 1 then 0 (tag W: sforzando 1.982,
		// sfizz and liquidsfz renders swing between the full depth and
		// none).
		{"pulse75", LFOPulse75, []float64{1, 1, 1, 1, 0, 0}},
		{"square", LFOSquare, []float64{1, 1, 1, 0, 0, 0}},
		{"pulse25", LFOPulse25, []float64{1, 1, 0, 0, 0, 0}},
		{"pulse12", LFOPulse12, []float64{1, 1, 0, 0, 0, 0}},
		{"ramp up", LFORampUp, []float64{-1, -0.8, -0.4, 0.2, 0.6, 0.9}},
		{"ramp down", LFORampDown, []float64{1, 0.8, 0.4, -0.2, -0.6, -0.9}},
		{"unknown", LFOWave(9), []float64{0, 0, 0, 0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, ph := range phases {
				got := lfoAt(RegionLFO{Wave: tc.wave, Frequency: 1}, ph)
				near(t, "output", got, tc.want[i], 1e-9)
			}
		})
	}
}

func TestRegionLFODelayFadePhase(t *testing.T) {
	for _, tc := range []struct {
		name string
		l    RegionLFO
		at   float64
		want float64
	}{
		{"silent in the delay", RegionLFO{Wave: LFOSquare, Frequency: 1, Delay: 0.5}, 0.4, 0},
		{"starts after the delay", RegionLFO{Wave: LFOSquare, Frequency: 1, Delay: 0.5}, 0.6, 1},
		{"phase counts from the delay", RegionLFO{Wave: LFOSquare, Frequency: 1, Delay: 0.5}, 1.1, 0},
		{"fade starts at zero", RegionLFO{Wave: LFOSquare, Frequency: 1, Fade: 0.4}, 0, 0},
		{"fade halfway", RegionLFO{Wave: LFOSquare, Frequency: 1, Fade: 0.4}, 0.2, 0.5},
		{"fade done", RegionLFO{Wave: LFOSquare, Frequency: 1, Fade: 0.4}, 0.45, 1},
		{"fade after delay", RegionLFO{Wave: LFOSquare, Frequency: 1, Delay: 1.0 / 8, Fade: 0.25}, 0.25, 0.5},
		{"start phase", RegionLFO{Wave: LFOSine, Frequency: 1, Phase: 0.25}, 0, 1},
		{"start phase wraps", RegionLFO{Wave: LFOSine, Frequency: 1, Phase: 1.25}, 0, 1},
		{"start phase then runs", RegionLFO{Wave: LFOSine, Frequency: 1, Phase: 0.25}, 0.5, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			near(t, "output", lfoAt(tc.l, tc.at), tc.want, 1e-9)
		})
	}
}

func TestRegionLFOSampleHold(t *testing.T) {
	run := func(stamp uint64) []float64 {
		w := &wtMods{}
		r := &Region{LFOs: []RegionLFO{{Wave: LFOSampleHold, Frequency: 2}}}
		b := w.lfoBank(r)
		w.seedLFOs(stamp)
		var out []float64
		for i := 1; i <= 40; i++ { // 4 cycles in steps of 0.05 s.
			b.t = float64(i) * 0.05
			b.step(w, nil, nil)
			b.commit()
			out = append(out, b.val[0])
		}
		return out
	}
	a := run(7)
	changes := 0
	for i, x := range a {
		if x < -1 || x > 1 {
			t.Fatalf("value %v out of range", x)
		}
		// sfzformat.com lfoN_wave 12, sample and hold: "a random value
		// between -1 and 1 twice per period". At 2 Hz a half period is
		// 0.25 s, so with 0.05 s steps the value may change only at
		// multiples of 5 steps (index 4, 9, ...), and 4 cycles hold 8
		// values: 7 changes after the first draw at note on (a draw can
		// repeat a value only with probability 0). A once per cycle
		// draw changes about 4 times and fails the lower bound.
		if i > 0 && x != a[i-1] {
			changes++
			if (i+1)%5 != 0 {
				t.Errorf("value changed at step %d, inside a half cycle", i)
			}
		}
	}
	if changes < 7 || changes > 8 {
		t.Errorf("held value changed %d times in 4 cycles, want 7 to 8 (twice per period)", changes)
	}
	b := run(7)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("same stamp gives different values at %d", i)
		}
	}
	if c := run(8); c[0] == a[0] && c[39] == a[39] {
		t.Error("a different note gives the same values")
	}
}

func lfoRegion(sample int, lfos []RegionLFO, mods ...Modulator) Region {
	r := modRegion(sample, mods...)
	r.NoDefaultVelocity = true
	r.LFOs = lfos
	return r
}

func lfoSrc(i uint8) ModInput { return ModInput{Source: ModSourceLFO, Index: i} }

// toggles counts the changes of a signal across its geometric middle.
func toggles(g []float64) int {
	lo, hi := g[0], g[0]
	for _, x := range g {
		lo, hi = math.Min(lo, x), math.Max(hi, x)
	}
	mid := math.Sqrt(lo * hi)
	n := 0
	for i := 1; i < len(g); i++ {
		if (g[i-1] < mid) != (g[i] < mid) {
			n++
		}
	}
	return n
}

func TestRegionLFOPitchSwing(t *testing.T) {
	r := lfoRegion(wtSine441, []RegionLFO{{Wave: LFOSquare, Frequency: 2}},
		Modulator{Source: lfoSrc(0), Dest: ModDestPitch, Amount: 1200})
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, wtTestRate)
	// High half cycle (0 to 0.25 s) an octave up, low half (0) unshifted.
	near(t, "high", wtFrequency(l[2000:10000], wtTestRate), 882, 15)
	near(t, "low", wtFrequency(l[13000:21000], wtTestRate), 441, 8)
}

func TestRegionLFOPanSwing(t *testing.T) {
	r := lfoRegion(wtConstant, []RegionLFO{{Wave: LFOSine, Frequency: 4}},
		Modulator{Source: lfoSrc(0), Dest: ModDestPan, Amount: 1})
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, rr := wtRender(e, wtTestRate/2)
	var right, left int
	for i := 0; i < len(l); i += wtControl {
		switch {
		case rr[i] > 3*l[i]:
			right++
		case l[i] > 3*rr[i]:
			left++
		}
	}
	// 2 cycles in the half second: about a quarter of the time each hard side.
	if right < 30 || left < 30 {
		t.Errorf("hard right for %d ticks, hard left for %d, want the pan to swing", right, left)
	}
}

func TestRegionLFOFrequencyModulation(t *testing.T) {
	atten := func(i uint8) Modulator {
		return Modulator{Source: lfoSrc(i), Dest: ModDestAttenuation, Amount: 20}
	}
	ticks := func(r Region, cc20 uint8, from, to float64) []float64 {
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		p := e.params[0]
		p.cc[20] = cc20
		e.setChannel(0, p)
		e.noteOn(0, 69, 127)
		l, rr := wtRender(e, int(to*wtTestRate))
		var g []float64
		for i := int(from * wtTestRate); i < len(l); i += wtControl {
			g = append(g, math.Hypot(float64(l[i]), float64(rr[i])))
		}
		return g
	}
	t.Run("controller", func(t *testing.T) {
		r := lfoRegion(wtConstant, []RegionLFO{{Wave: LFOSquare, Frequency: 0}},
			atten(0), Modulator{
				Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestLFOFrequency,
				Amount: 16.0 * 128 / 127, // 8 Hz at the controller value 64 of 127.
			})
		// cc 64 reads 0.5: 8 Hz is 16 toggles in a second.
		n := toggles(ticks(r, 64, 0, 1))
		if n < 14 || n > 18 {
			t.Errorf("toggles = %d at cc 64, want about 16", n)
		}
		if n := toggles(ticks(r, 0, 0, 1)[1:]); n != 0 {
			t.Errorf("toggles = %d at cc 0, want a still LFO", n)
		}
	})
	t.Run("other LFO", func(t *testing.T) {
		// LFO 1 is a 1 Hz square, 1 then 0. LFO 0 runs at 4 Hz plus 4 Hz
		// times LFO 1: 8 Hz in the first half second and 4 Hz in the second.
		r := lfoRegion(wtConstant, []RegionLFO{
			{Wave: LFOSquare, Frequency: 4},
			{Wave: LFOSquare, Frequency: 1},
		}, atten(0), Modulator{Source: lfoSrc(1), Dest: ModDestLFOFrequency, DestIndex: 0, Amount: 4})
		g := ticks(r, 0, 0, 1)
		half := len(g) / 2
		if n := toggles(g[:half-4]); n < 6 || n > 10 {
			t.Errorf("first half: %d toggles, want about 8", n)
		}
		if n := toggles(g[half+4:]); n < 2 || n > 5 {
			t.Errorf("second half: %d toggles, want about 4", n)
		}
	})
	t.Run("LFOs modulating each other", func(t *testing.T) {
		r := lfoRegion(wtConstant, []RegionLFO{
			{Wave: LFOSine, Frequency: 5},
			{Wave: LFOSine, Frequency: 5},
		}, atten(0),
			Modulator{Source: lfoSrc(1), Dest: ModDestLFOFrequency, DestIndex: 0, Amount: 2},
			Modulator{Source: lfoSrc(0), Dest: ModDestLFOFrequency, DestIndex: 1, Amount: 2})
		g := ticks(r, 0, 0, 1)
		for _, x := range g {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				t.Fatal("output is not finite")
			}
		}
		if n := toggles(g); n < 6 {
			t.Errorf("toggles = %d, want the LFOs to run", n)
		}
	})
	t.Run("index past the end reads zero", func(t *testing.T) {
		r := lfoRegion(wtConstant, []RegionLFO{{Wave: LFOSquare, Frequency: 5}}, atten(3))
		g := ticks(r, 0, 0, 0.2)
		base := lfoRegion(wtConstant, nil)
		b := ticks(base, 0, 0, 0.2)
		near(t, "gain", g[len(g)-1], b[len(b)-1], 1e-6)
	})
}

func TestRegionWithoutLFOsHasNoLFOState(t *testing.T) {
	r := modRegion(wtConstant, Modulator{Source: ModInput{Source: ModSourceCC, CC: 1}, Dest: ModDestPan, Amount: 1})
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	wtRender(e, 256)
	if e.voices[0].m == nil || e.voices[0].m.lfos != nil {
		t.Error("a region without LFOs must not allocate LFO state")
	}
}

func BenchmarkWavetableRenderLFOs(b *testing.B) {
	for _, tc := range []struct {
		name string
		lfos []RegionLFO
		mods []Modulator
	}{
		{"none", nil, nil},
		{"two LFOs", []RegionLFO{{Wave: LFOSine, Frequency: 5}, {Wave: LFOTriangle, Frequency: 0.5, Delay: 0.1}}, []Modulator{
			{Source: lfoSrc(0), Dest: ModDestPitch, Amount: 20},
			{Source: lfoSrc(1), Dest: ModDestPan, Amount: 0.5},
			{Source: lfoSrc(1), Dest: ModDestLFOFrequency, DestIndex: 0, Amount: 1},
		}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			r := wtTestRegion(wtSine441)
			r.FilterCutoff, r.FilterQ = 3000, 3
			r.VolumeEnvelope = DAHDSR{Attack: 0.01, Sustain: 3, Release: 0.3}
			r.LFOs, r.Modulators = tc.lfos, tc.mods
			e := wtTestEngine(wtTestTable(wtTestPreset(r)))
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
