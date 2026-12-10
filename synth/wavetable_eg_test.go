package synth

import (
	"math"
	"testing"
)

const egTick = float64(wtControl) / wtTestRate // seconds per control tick.

// egTicks is a time of n control ticks, in seconds.
func egTicks(n int) float64 { return float64(n) * egTick }

// egPlay plays a held note of r on a constant sample, noteOff after hold
// ticks, and returns the gain at the end of each of hold+after ticks. ended
// is the first tick after which the engine had no voice, or -1.
func egPlay(r Region, hold, after int) (gain []float64, ended int) {
	e := wtTestEngine(modTable(r))
	e.noteOn(0, 69, 127)
	ended = -1
	for i := 0; i < hold+after; i++ {
		if i == hold {
			e.noteOff(0, 69)
		}
		l, rr := wtRender(e, wtControl)
		gain = append(gain, wtGain(l, rr, wtControl-1))
		if ended < 0 && !e.active() {
			ended = i
		}
	}
	return gain, ended
}

func egRegion(env RegionEnvelope, mods ...Modulator) Region {
	r := modRegion(wtConstant, mods...)
	r.Envelopes = []RegionEnvelope{env}
	return r
}

func TestRegionEnvelopeAmplitude(t *testing.T) {
	pts := []EnvelopeSegment{{Time: egTicks(10), Level: 1}, {Time: egTicks(10), Level: 0.5}, {Time: egTicks(10), Level: 0}}
	for _, tc := range []struct {
		name       string
		env        RegionEnvelope
		hold       int
		at         map[int]float64 // tick index to expected gain.
		endsAfter  int             // the voice must have ended by this tick, 0 for never.
		stillAfter int             // the voice must still play at this tick, 0 for no check.
	}{
		{
			name: "segments, sustain hold and release",
			env:  RegionEnvelope{Points: pts, Sustain: 1, Amplitude: true},
			hold: 40,
			at:   map[int]float64{4: 0.5, 9: 1, 14: 0.75, 19: 0.5, 39: 0.5, 44: 0.25},
			// Released at tick 40: 10 ticks to the last point, then the fade.
			endsAfter: 54, stillAfter: 48,
		},
		{
			name: "release before the sustain point continues from the current level",
			env:  RegionEnvelope{Points: pts, Sustain: 1, Amplitude: true},
			hold: 5,
			// Level 0.5 at the release, then the 10 tick segment to level 0.
			at:        map[int]float64{4: 0.5, 9: 0.25},
			endsAfter: 20, stillAfter: 12,
		},
		{
			name: "no sustain point runs through and holds the last level",
			env: RegionEnvelope{Points: []EnvelopeSegment{
				{Time: egTicks(10), Level: 1}, {Time: egTicks(10), Level: 0.2},
			}, Sustain: -1, Amplitude: true},
			hold: 60,
			at:   map[int]float64{9: 1, 14: 0.6, 19: 0.2, 55: 0.2},
			// Note off changes nothing: the voice ends right after it.
			endsAfter: 70,
		},
		{
			name: "starts at the level of the first point when its time is 0",
			env: RegionEnvelope{Points: []EnvelopeSegment{
				{Level: 0.8}, {Time: egTicks(10), Level: 0.4},
			}, Sustain: 1, Amplitude: true},
			hold: 20, endsAfter: 25,
			at: map[int]float64{0: 0.8 - 0.4*egTicks(1)/egTicks(10), 9: 0.4, 19: 0.4},
		},
		{
			name: "ends at level 0 without a sustain point",
			env: RegionEnvelope{Points: []EnvelopeSegment{
				{Time: egTicks(5), Level: 1}, {Time: egTicks(5), Level: 0},
			}, Sustain: -1, Amplitude: true},
			hold: 100, endsAfter: 20,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, ended := egPlay(egRegion(tc.env), tc.hold, 30)
			for i, want := range tc.at {
				near(t, "gain at tick "+string(rune('0'+i/10))+string(rune('0'+i%10)), g[i], want, 0.03)
			}
			if tc.endsAfter > 0 && (ended < 0 || ended > tc.endsAfter) {
				t.Errorf("voice ended at tick %d, want by %d", ended, tc.endsAfter)
			}
			if tc.endsAfter == 0 && ended >= 0 {
				t.Errorf("voice ended at tick %d, want it to play on", ended)
			}
			if tc.stillAfter > 0 && ended >= 0 && ended < tc.stillAfter {
				t.Errorf("voice ended at tick %d, want it to play to %d", ended, tc.stillAfter)
			}
		})
	}
}

// The spec's own check, sfzformat.com egN_shapeX: "Past 10 or -10, there's
// little difference - at that point, the envelope is practically a
// horizontal line". At shape +10 the level at half time must be near 0.
func TestRegionEnvelopeShapeTen(t *testing.T) {
	env := RegionEnvelope{Points: []EnvelopeSegment{{Time: egTicks(20), Level: 1, Shape: 10}}, Amplitude: true}
	g, _ := egPlay(egRegion(env), 30, 0)
	if g[9] >= 0.01 {
		t.Errorf("level at half time with shape 10 = %.4f, want under 0.01", g[9])
	}
	near(t, "gain at the end", g[19], 1, 0.03)
}

// The curve formula is a design choice, spec silent (the page gives no
// formula): level = expm1(shape*x)/expm1(shape) for time fraction x. This
// pins it; the values are restated by hand: shape 3 at x=0.5 is
// (e^1.5-1)/(e^3-1) = 0.1824, shape 8 gives (e^4-1)/(e^8-1) = 0.0180.
func TestRegionEnvelopeShape(t *testing.T) {
	for _, shape := range []float64{0, 3, -3, 8, -8} {
		env := RegionEnvelope{Points: []EnvelopeSegment{{Time: egTicks(20), Level: 1, Shape: shape}}, Amplitude: true}
		g, _ := egPlay(egRegion(env), 30, 0)
		want := 0.5
		if shape != 0 {
			want = math.Expm1(shape/2) / math.Expm1(shape) // the pinned formula.
		}
		near(t, "gain at half time", g[9], want, 0.03)
		near(t, "gain at the end", g[19], 1, 0.03)
	}
	// Direction: slow then fast is below the line, fast then slow above.
	slow, _ := egPlay(egRegion(RegionEnvelope{Points: []EnvelopeSegment{{Time: egTicks(20), Level: 1, Shape: 4}}, Amplitude: true}), 30, 0)
	fast, _ := egPlay(egRegion(RegionEnvelope{Points: []EnvelopeSegment{{Time: egTicks(20), Level: 1, Shape: -4}}, Amplitude: true}), 30, 0)
	if !(slow[9] < 0.5 && fast[9] > 0.5) {
		t.Errorf("positive shape %.3f and negative shape %.3f at half time, want below and above 0.5", slow[9], fast[9])
	}
}

func TestRegionEnvelopeAmplitudeReplacesVolumeEnvelope(t *testing.T) {
	env := RegionEnvelope{Points: []EnvelopeSegment{{Time: egTicks(5), Level: 1}}, Amplitude: true}
	r := egRegion(env)
	r.VolumeEnvelope = DAHDSR{Delay: 1, Attack: 1, Release: 5} // would be silent for a second.
	g, _ := egPlay(r, 20, 0)
	near(t, "gain at tick 9", g[9], 1, 0.03)
}

func TestRegionEnvelopeCutFadesAmplitude(t *testing.T) {
	env := RegionEnvelope{Points: []EnvelopeSegment{{Time: egTicks(2), Level: 1}}, Sustain: 0, Amplitude: true}
	e := wtTestEngine(modTable(egRegion(env)))
	e.noteOn(0, 69, 127)
	wtRender(e, 20*wtControl)
	e.soundOff(0)
	wtRender(e, int(math.Ceil(wtCutSeconds*wtTestRate))+4*wtControl)
	if e.active() {
		t.Error("the voice is still playing after the cut fade")
	}
}

// egFreq plays a held note of r on a sine and measures the frequency in
// the window from..to seconds.
func egFreq(r Region, from, to float64) float64 {
	e := wtTestEngine(modTable(r))
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, int(to*wtTestRate))
	return wtFrequency(l[int(from*wtTestRate):], wtTestRate)
}

func TestRegionEnvelopeModulation(t *testing.T) {
	env := RegionEnvelope{Points: []EnvelopeSegment{{Time: 0.5, Level: 1}}, Sustain: 0}
	pitch := func(idx uint8, neg bool) Region {
		r := egRegion(env, Modulator{
			Source: ModInput{Source: ModSourceEnvelope, Index: idx, Negative: neg},
			Dest:   ModDestPitch, Amount: 1200,
		})
		r.Sample = wtSine441
		return r
	}
	for _, tc := range []struct {
		name string
		r    Region
		want float64
	}{
		{"pitch rises an octave", pitch(0, false), 882},
		{"inverted source falls an octave", pitch(0, true), 220.5},
		{"index past the end reads 0", pitch(3, false), 441},
	} {
		t.Run(tc.name, func(t *testing.T) {
			near(t, "frequency after the envelope", egFreq(tc.r, 0.6, 0.8), tc.want, tc.want*0.01)
		})
	}
	t.Run("pitch starts at the first level", func(t *testing.T) {
		near(t, "frequency at the start", egFreq(pitch(0, false), 0, 0.02), 441, 441*0.05)
	})
	t.Run("cutoff opens", func(t *testing.T) {
		r := egRegion(env, Modulator{
			Source: ModInput{Source: ModSourceEnvelope}, Dest: ModDestFilterCutoff, Amount: 4800,
		})
		r.Sample = wtSine4410
		r.FilterCutoff = 500
		e := wtTestEngine(modTable(r))
		e.noteOn(0, 69, 127)
		l, _ := wtRender(e, int(0.8*wtTestRate))
		early := wtRMS(l[2000:4000])
		late := wtRMS(l[int(0.6*wtTestRate):])
		dry := r
		dry.FilterCutoff, dry.Modulators = 0, nil
		d := wtTestEngine(modTable(dry))
		d.noteOn(0, 69, 127)
		dl, _ := wtRender(d, int(0.8*wtTestRate))
		ref := wtRMS(dl[int(0.6*wtTestRate):])
		// After 0.5 s the envelope is at 1, so the cutoff is 500 Hz plus
		// 4800 cents = 8000 Hz; the RBJ cookbook lowpass (Q 0.7071) at 8 kHz
		// passes 4410 Hz at 0.9685. A filter that stays shut reads 0.012.
		near(t, "late over dry", late/ref, 0.968, 0.03)
		// Early the cutoff is at most 500 Hz*2^(4*0.18), under 830 Hz, where
		// the gain is under 0.04.
		if early > 0.1*ref {
			t.Errorf("early rms %.4f against dry %.4f, want the shut filter to pass under 0.1", early, ref)
		}
	})
}

func TestRegionEnvelopeModulationDoesNotAllocate(t *testing.T) {
	e := egEngine(32)
	l, r := make([]float32, 512), make([]float32, 512)
	e.render(l, r)
	if n := testing.AllocsPerRun(20, func() { e.render(l, r) }); n != 0 {
		t.Errorf("render allocates %v times per call, want 0", n)
	}
}

// egEngine plays n notes of a region with an amplitude envelope and an
// envelope to pitch.
func egEngine(n int) *wtEngine {
	r := modRegion(wtSine441, Modulator{
		Source: ModInput{Source: ModSourceEnvelope, Index: 1}, Dest: ModDestPitch, Amount: 100,
	})
	r.Envelopes = []RegionEnvelope{
		{Points: []EnvelopeSegment{{Time: 0.01, Level: 1}, {Time: 100, Level: 0.5}}, Sustain: 1, Amplitude: true},
		{Points: []EnvelopeSegment{{Time: 2, Level: 1}}, Sustain: 0},
	}
	e := wtTestEngine(modTable(r))
	for k := 0; k < n; k++ {
		e.noteOn(0, uint8(40+k), 100)
	}
	return e
}

func BenchmarkWavetableRenderEnvelopes(b *testing.B) {
	e := egEngine(32)
	l, r := make([]float32, 512), make([]float32, 512)
	b.ReportAllocs()
	for b.Loop() {
		e.render(l, r)
	}
}
