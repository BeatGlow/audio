package synth

import (
	"math"
	"testing"
)

func TestModInputShapeLiveSources(t *testing.T) {
	table := make([]float32, 128)
	for i := range table {
		table[i] = float32(i) / 127 * float32(i) / 127 // x squared.
	}
	for _, tc := range []struct {
		name   string
		in     ModInput
		signed bool
		x      float64
		want   float64
	}{
		{"unipolar linear", ModInput{}, false, 0.25, 0.25},
		{"unipolar negative", ModInput{Negative: true}, false, 0.25, 0.75},
		{"unipolar concave", ModInput{Curve: ModCurveConcave}, false, 0.5, wtConcave(0.5)},
		{"unipolar convex", ModInput{Curve: ModCurveConvex}, false, 0.5, wtConvex(0.5)},
		{"unipolar switch below", ModInput{Curve: ModCurveSwitch}, false, 0.49, 0},
		{"unipolar switch at half", ModInput{Curve: ModCurveSwitch}, false, 0.5, 1},
		{"unipolar bipolar linear", ModInput{Bipolar: true}, false, 0.25, -0.5},
		{"unipolar bipolar concave mirrored", ModInput{Bipolar: true, Curve: ModCurveConcave}, false, 0.25, -wtConcave(0.5)},
		{"unipolar bipolar switch", ModInput{Bipolar: true, Curve: ModCurveSwitch}, false, 0.25, -1},
		{"unipolar table", ModInput{Table: table}, false, 0.5, float64(table[64])},
		{"unipolar bipolar table", ModInput{Table: table, Bipolar: true}, false, 0, -1},
		{"lfo linear", ModInput{}, true, -0.4, -0.4},
		{"lfo bipolar flag ignored", ModInput{Bipolar: true}, true, -0.4, -0.4},
		{"lfo negative", ModInput{Negative: true}, true, 0.4, -0.4},
		{"lfo concave mirrored", ModInput{Curve: ModCurveConcave}, true, -0.4, -wtConcave(0.4)},
		{"lfo convex", ModInput{Curve: ModCurveConvex}, true, 0.4, wtConvex(0.4)},
		{"lfo switch negative", ModInput{Curve: ModCurveSwitch}, true, -0.1, -1},
		{"lfo switch zero", ModInput{Curve: ModCurveSwitch}, true, 0, 1},
		{"lfo table", ModInput{Table: table}, true, -1, -1},
		{"lfo table middle", ModInput{Table: table}, true, 0, 2*float64(table[64]) - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got float64
			if tc.signed {
				got = tc.in.shapeSigned(tc.x)
			} else {
				got = tc.in.shapeUnit(tc.x)
			}
			near(t, "shaped", got, tc.want, 1e-9)
		})
	}
}

// liveGains renders a held constant-sample note and returns the stereo gain
// of the last frame of each control tick for n ticks.
func liveGains(r Region, n int) (gl, gr []float64) {
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, rr := wtRender(e, n*wtControl)
	for i := range n {
		gl = append(gl, math.Abs(float64(l[i*wtControl+wtControl-1])))
		gr = append(gr, math.Abs(float64(rr[i*wtControl+wtControl-1])))
	}
	return gl, gr
}

func TestWavetableVolumeEnvelopeSource(t *testing.T) {
	t.Run("attenuation follows the decay", func(t *testing.T) {
		r := modRegion(wtConstant, Modulator{
			Source: ModInput{Source: ModSourceVolEnv}, Dest: ModDestAttenuation, Amount: 20,
		})
		r.NoDefaultVelocity = true
		r.VolumeEnvelope.Decay = 0.05
		r.VolumeEnvelope.Sustain = 48 // level 1-48/96 = 0.5, so 10 dB extra.
		base := r
		base.Modulators = nil
		g, _ := liveGains(r, 400)
		b, _ := liveGains(base, 400)
		near(t, "sustain gain ratio", g[399]/b[399], math.Pow(10, -10.0/20), 0.002)
		// At the first ticks the envelope is still near full level.
		if g[0]/b[0] > 0.5 {
			t.Errorf("first tick ratio %v, want about 0.1 for a full level volume envelope", g[0]/b[0])
		}
	})
	t.Run("attenuation follows the attack", func(t *testing.T) {
		r := modRegion(wtConstant, Modulator{
			Source: ModInput{Source: ModSourceVolEnv}, Dest: ModDestAttenuation, Amount: 20,
		})
		r.NoDefaultVelocity = true
		r.VolumeEnvelope.Attack = 0.2
		base := r
		base.Modulators = nil
		g, _ := liveGains(r, 600)
		b, _ := liveGains(base, 600)
		// At 0.1 s the level is 0.5: 10 dB extra attenuation.
		i := int(0.1*wtTestRate)/wtControl - 1
		near(t, "ratio mid attack", g[i]/b[i], math.Pow(10, -10.0/20), 0.03)
		near(t, "ratio after attack", g[599]/b[599], 0.1, 0.002)
	})
	t.Run("pitch", func(t *testing.T) {
		r := modRegion(wtSine441, Modulator{
			Source: ModInput{Source: ModSourceVolEnv}, Dest: ModDestPitch, Amount: 1200,
		})
		r.NoDefaultVelocity = true
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		e.noteOn(0, 69, 127)
		l, _ := wtRender(e, 8000)
		// The ramps settle within a tick: full level doubles the pitch.
		near(t, "frequency", wtFrequency(l[4000:8000], wtTestRate), 882, 10)
	})
	t.Run("release", func(t *testing.T) {
		r := modRegion(wtConstant, Modulator{
			Source: ModInput{Source: ModSourceVolEnv}, Dest: ModDestPan, Amount: 1,
		})
		r.NoDefaultVelocity = true
		r.VolumeEnvelope.Release = 1
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		e.noteOn(0, 69, 127)
		wtRender(e, 2000)
		l, rr := wtRender(e, 64)
		if rr[63] < 5*l[63] {
			t.Fatalf("held: left %v right %v, want pan hard right at full level", l[63], rr[63])
		}
		e.noteOff(0, 69)
		wtRender(e, wtTestRate/2)
		l, rr = wtRender(e, 64)
		// Half of the 1 s release is 50 dB, so the level is about 0.48.
		if rr[63] > 3*l[63] || rr[63] < l[63] {
			t.Errorf("releasing: left %v right %v, want pan back near the middle", l[63], rr[63])
		}
	})
}

func TestWavetableModulationEnvelopeSource(t *testing.T) {
	r := modRegion(wtSine441, Modulator{
		Source: ModInput{Source: ModSourceModEnv}, Dest: ModDestPitch, Amount: 1200,
	})
	r.NoDefaultVelocity = true
	r.ModulationEnvelope.Sustain = 0.5
	r.ModulationEnvelope.Decay = 0.01
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, 12000)
	near(t, "frequency at the sustain", wtFrequency(l[8000:12000], wtTestRate), 441*math.Sqrt2, 8)
}

func TestWavetableLFOSources(t *testing.T) {
	swing := func(t *testing.T, r Region, pan bool) (lo, hi float64) {
		t.Helper()
		gl, gr := liveGains(r, 700)
		lo, hi = math.Inf(1), 0.0
		for i := 100; i < len(gl); i++ {
			v := gl[i]
			if pan {
				v = gl[i] / math.Max(gr[i], 1e-9)
			}
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
		return lo, hi
	}
	for _, tc := range []struct {
		name string
		src  ModSource
		dest ModDest
		amt  float64
		set  func(*Region)
	}{
		{"mod lfo pan", ModSourceModLFO, ModDestPan, 1, func(r *Region) { r.ModulationLFO.Frequency = 4 }},
		{"vib lfo pan, no vibrato depth", ModSourceVibLFO, ModDestPan, 1, func(r *Region) { r.VibratoLFO.Frequency = 4 }},
		{"mod lfo attenuation", ModSourceModLFO, ModDestAttenuation, 20, func(r *Region) { r.ModulationLFO.Frequency = 4 }},
		{"vib lfo attenuation", ModSourceVibLFO, ModDestAttenuation, 20, func(r *Region) { r.VibratoLFO.Frequency = 4 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := modRegion(wtConstant, Modulator{Source: ModInput{Source: tc.src}, Dest: tc.dest, Amount: tc.amt})
			r.NoDefaultVelocity = true
			tc.set(&r)
			lo, hi := swing(t, r, tc.dest == ModDestPan)
			switch tc.dest {
			case ModDestPan:
				if lo > 0.5 || hi < 2 {
					t.Errorf("left over right ranges %.2f to %.2f, want a swing to both sides", lo, hi)
				}
			default:
				if hi/lo < 5 {
					t.Errorf("gain ranges %.3f to %.3f, want a swing of 10 dB or more", lo, hi)
				}
			}
		})
	}
	t.Run("negative inverts", func(t *testing.T) {
		mk := func(neg bool) []float64 {
			r := modRegion(wtConstant, Modulator{
				Source: ModInput{Source: ModSourceModLFO, Negative: neg}, Dest: ModDestPan, Amount: 1,
			})
			r.NoDefaultVelocity = true
			r.ModulationLFO.Frequency = 4
			_, gr := liveGains(r, 300)
			return gr
		}
		a, b := mk(false), mk(true)
		// At the first quarter period the LFO is positive: pan right
		// raises the right gain, the inverted LFO lowers it.
		i := int(wtTestRate/16) / wtControl
		if a[i] <= b[i] {
			t.Errorf("right gain %v against inverted %v, want the inverted LFO to pan left", a[i], b[i])
		}
	})
}

func TestWavetableLiveSourcesAtNoteOn(t *testing.T) {
	// Note on destinations see 0 from these sources, so the attack is the
	// region's own.
	for _, src := range []ModSource{ModSourceVolEnv, ModSourceModEnv, ModSourceModLFO, ModSourceVibLFO} {
		r := modRegion(wtConstant, Modulator{Source: ModInput{Source: src}, Dest: ModDestVolAttack, Amount: 2400})
		r.NoDefaultVelocity = true
		r.VolumeEnvelope.Attack = 0.05
		r.ModulationLFO.Frequency, r.VibratoLFO.Frequency = 4, 4
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		e.noteOn(0, 69, 127)
		l, rr := wtRender(e, wtTestRate/4)
		near(t, "gain at 0.1 s", wtGain(l, rr, 4410)/wtGain(l, rr, 11000), 1, 0.001)
	}
}
