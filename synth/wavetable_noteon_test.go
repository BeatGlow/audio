package synth

import (
	"math"
	"testing"
)

var noteOnCC20 = ModInput{Source: ModSourceCC, CC: 20}

// noteOnEngine returns an engine for r with CC 20 at cc.
func noteOnEngine(r Region, cc uint8) *wtEngine {
	e := wtTestEngine(modTable(r))
	e.params[0].cc[20] = cc
	return e
}

// firstSound is the time in seconds of the first frame above 0.1.
func firstSound(l, r []float32) float64 {
	for i := range l {
		if wtGain(l, r, i) > 0.1 {
			return float64(i) / wtTestRate
		}
	}
	return -1
}

func TestNoteOnDelayModulation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cc     uint8
		amount float64
		want   float64
	}{
		{"cc at 0 keeps the delay", 0, 0.05, 0.01},
		{"cc at 64 adds half the amount", 64, 0.05, 0.035},
		{"a negative sum stops at zero", 127, -1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := modRegion(wtConstant, Modulator{Source: noteOnCC20, Dest: ModDestDelay, Amount: tc.amount})
			r.Delay = 0.01
			e := noteOnEngine(r, tc.cc)
			e.noteOn(0, 69, 127)
			l, rr := wtRender(e, int(0.2*wtTestRate))
			near(t, "first sound", firstSound(l, rr), tc.want, 0.003)
		})
	}
}

func TestNoteOnDelayIsFixedAtNoteOn(t *testing.T) {
	r := modRegion(wtConstant, Modulator{Source: noteOnCC20, Dest: ModDestDelay, Amount: 0.05})
	e := noteOnEngine(r, 127)
	e.noteOn(0, 69, 127)
	e.params[0].cc[20] = 0
	l, rr := wtRender(e, int(0.2*wtTestRate))
	near(t, "first sound of the note that began at cc 127", firstSound(l, rr), 0.0496, 0.003)
}

func TestNoteOnLFOModulation(t *testing.T) {
	sq := []RegionLFO{{Wave: LFOSquare, Frequency: 2}}
	pitch := func(dest ModDest, amount float64) Region {
		return lfoRegion(wtSine441, sq,
			Modulator{Source: lfoSrc(0), Dest: ModDestPitch, Amount: 1200},
			Modulator{Source: noteOnCC20, Dest: dest, Amount: amount})
	}
	// The square LFO starts high (1): an octave up at 882 Hz, in 0.045 to
	// 0.23 s; its low half is 0.
	freq := func(r Region, cc uint8) float64 {
		e := noteOnEngine(r, cc)
		e.noteOn(0, 69, 127)
		l, _ := wtRender(e, wtTestRate/2)
		return wtFrequency(l[2000:10000], wtTestRate)
	}
	near(t, "unmodulated", freq(pitch(ModDestLFODelay, 1), 0), 882, 15)
	near(t, "delay of 0.5 s holds the pitch", freq(pitch(ModDestLFODelay, 1), 64), 441, 8)
	near(t, "phase of half a cycle starts low (0)", freq(pitch(ModDestLFOPhase, 1), 64), 441, 8)
	// A fade of 1 s (amount 2 times cc 64 read as 0.5) ramps the octave
	// swing up linearly: the pitch is 441*2^(t/1 s) while the LFO is high.
	// Over the window 0.0454 to 0.2268 s the mean frequency is
	// 441*(2^0.2268 - 2^0.0454)/(ln2*0.1814) = 485 Hz, which the zero
	// crossings measure. A fade four times too short (0.25 s) gives about 645 Hz
	// and no fade 882 Hz, both outside 10 Hz.
	near(t, "fade in of 1 s", freq(pitch(ModDestLFOFade, 2), 64), 485, 10)
}

func TestNoteOnLFOIndexOutOfRangeDoesNothing(t *testing.T) {
	r := lfoRegion(wtSine441, []RegionLFO{{Wave: LFOSquare, Frequency: 2}},
		Modulator{Source: lfoSrc(0), Dest: ModDestPitch, Amount: 1200},
		Modulator{Source: noteOnCC20, Dest: ModDestLFODelay, DestIndex: 7, Amount: 1})
	e := noteOnEngine(r, 64)
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, wtTestRate/2)
	near(t, "frequency", wtFrequency(l[2000:10000], wtTestRate), 882, 15)
}

func TestNoteOnLFOLeavesRegionAlone(t *testing.T) {
	r := lfoRegion(wtSine441, []RegionLFO{{Wave: LFOSquare, Frequency: 2}},
		Modulator{Source: lfoSrc(0), Dest: ModDestPitch, Amount: 1200},
		Modulator{Source: noteOnCC20, Dest: ModDestLFODelay, Amount: 1},
		Modulator{Source: noteOnCC20, Dest: ModDestLFOPhase, Amount: 1},
		Modulator{Source: noteOnCC20, Dest: ModDestLFOFade, Amount: 1})
	r.Envelopes = []RegionEnvelope{{Points: []EnvelopeSegment{{Time: 1, Level: 1}}, Sustain: 0}}
	r.Modulators = append(r.Modulators,
		Modulator{Source: noteOnCC20, Dest: ModDestEnvelopeTime, Amount: 1},
		Modulator{Source: noteOnCC20, Dest: ModDestEnvelopeLevel, Amount: -1},
		Modulator{Source: noteOnCC20, Dest: ModDestEnvelopeShape, Amount: 3})
	e := noteOnEngine(r, 100)
	e.noteOn(0, 69, 127)
	wtRender(e, 2000)
	if got := e.wt.Presets[0].Regions[0]; got.LFOs[0] != (RegionLFO{Wave: LFOSquare, Frequency: 2}) ||
		got.Envelopes[0].Points[0] != (EnvelopeSegment{Time: 1, Level: 1}) {
		t.Errorf("the region changed: %+v %+v", got.LFOs, got.Envelopes)
	}
}

func TestNoteOnEnvelopeModulation(t *testing.T) {
	pts := func() []EnvelopeSegment {
		return []EnvelopeSegment{{Time: egTicks(10), Level: 1}, {Time: egTicks(10), Level: 0.5}}
	}
	play := func(mods []Modulator, cc uint8, ticks int) []float64 {
		r := egRegion(RegionEnvelope{Points: pts(), Sustain: 1, Amplitude: true}, mods...)
		e := noteOnEngine(r, cc)
		e.noteOn(0, 69, 127)
		var g []float64
		for range ticks {
			l, rr := wtRender(e, wtControl)
			g = append(g, wtGain(l, rr, wtControl-1))
		}
		return g
	}
	const half = 64 // cc 64 reads as 0.5.
	for _, tc := range []struct {
		name string
		mods []Modulator
		tick int
		want float64
		tol  float64
	}{
		{"time of the first point doubles", []Modulator{{Source: noteOnCC20, Dest: ModDestEnvelopeTime, DestPoint: 0, Amount: 2 * egTicks(10)}}, 9, 0.5, 0.06},
		{"time of the second point", []Modulator{{Source: noteOnCC20, Dest: ModDestEnvelopeTime, DestPoint: 1, Amount: 2 * egTicks(10)}}, 19, 0.75, 0.06},
		{"level of the second point", []Modulator{{Source: noteOnCC20, Dest: ModDestEnvelopeLevel, DestPoint: 1, Amount: -1}}, 40, 0, 0.02},
		{"level is clamped to 1", []Modulator{{Source: noteOnCC20, Dest: ModDestEnvelopeLevel, DestPoint: 1, Amount: 4}}, 40, 1, 0.01},
		{"shape bends the segment", []Modulator{{Source: noteOnCC20, Dest: ModDestEnvelopeShape, DestPoint: 0, Amount: 10}}, 5, math.Expm1(3) / math.Expm1(5), 0.02},
		{"a point that is not there", []Modulator{{Source: noteOnCC20, Dest: ModDestEnvelopeTime, DestPoint: 9, Amount: 1}}, 40, 0.5, 0.01},
		// A modulator for envelope 3 of a region with one envelope changes
		// nothing: the attack stays 10 ticks to level 1, and tick 9 (0
		// based) ends the tenth tick, where the gain is 1. A doubled
		// attack would read 0.5 and fail.
		{"an envelope that is not there", []Modulator{{Source: noteOnCC20, Dest: ModDestEnvelopeTime, DestIndex: 3, Amount: 1}}, 9, 1, 0.03},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := play(tc.mods, half, tc.tick+1)
			near(t, "gain", g[tc.tick], tc.want, tc.tol)
		})
	}
}

func TestNoteOnEnvelopeModulationAmplitudeAttackSteal(t *testing.T) {
	// The modulated first point is the attack of the voice, as for an
	// unmodulated envelope.
	r := egRegion(RegionEnvelope{Points: []EnvelopeSegment{{Time: egTicks(10), Level: 1}}, Sustain: 0, Amplitude: true},
		Modulator{Source: noteOnCC20, Dest: ModDestEnvelopeTime, Amount: 2 * egTicks(10)})
	e := noteOnEngine(r, 64)
	e.noteOn(0, 69, 127)
	if got := e.voices[0].ve.Attack; math.Abs(got-2*egTicks(10)) > 1e-9 {
		t.Errorf("attack %v, want %v", got, 2*egTicks(10))
	}
}

// dynamicRegion has a volume envelope with the modulators m, held at 0 dB.
func dynamicRegion(env DAHDSR, dynamic bool, m Modulator) Region {
	r := modRegion(wtConstant, m)
	r.DynamicVolumeEnvelope = dynamic
	r.NoDefaultVelocity = true
	r.VolumeEnvelope = env
	return r
}

// The sustain level keeps its note on value with a dynamic envelope too (W:
// sforzando 1.982, sfizz and liquidsfz renders hold it when the controller
// moves with ampeg_dynamic=1, over the sfzformat.com text).
func TestAmpegDynamicSustain(t *testing.T) {
	m := Modulator{Source: noteOnCC20, Dest: ModDestVolSustain, Amount: 40}
	for _, tc := range []struct {
		name    string
		dynamic bool
		want    float64
	}{
		{"static follows note on only", false, 1},
		{"dynamic keeps the note on sustain", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := noteOnEngine(dynamicRegion(DAHDSR{Decay: 0.01, Release: 0.05}, tc.dynamic, m), 0)
			e.noteOn(0, 69, 127)
			wtRender(e, 2000)
			e.params[0].cc[20] = 64
			wtRender(e, 2000)
			l, rr := wtRender(e, 200)
			near(t, "gain", wtGain(l, rr, 199), tc.want, 0.01)
		})
	}
}

func TestAmpegDynamicTimesNotYetReached(t *testing.T) {
	// A 0.2 s hold at 0 dB, the decay time scaled by the controller (-2400
	// timecents at cc 64, a quarter: 0.4 s of a 1.6 s decay for 100 dB).
	m := Modulator{Source: noteOnCC20, Dest: ModDestVolDecay, Amount: -4800}
	env := DAHDSR{Hold: 0.2, Decay: 1.6, Sustain: wtSilenceDB, Release: 0.05}
	gainAt := func(dynamic bool, cc uint8) float64 {
		e := noteOnEngine(dynamicRegion(env, dynamic, m), 0)
		e.noteOn(0, 69, 127)
		wtRender(e, 2000) // 0.045 s: still in the hold.
		e.params[0].cc[20] = cc
		l, rr := wtRender(e, int(0.3*wtTestRate)) // 0.2 s hold, 0.145 s of decay.
		return wtGain(l, rr, len(l)-1)
	}
	want := math.Pow(10, -100*0.145/0.4/20)
	near(t, "dynamic decay", gainAt(true, 64), want, 0.005)
	if s := gainAt(false, 64); s < 0.2 {
		t.Errorf("a static envelope followed the controller: gain %v", s)
	}
}

func TestAmpegDynamicStageUnderWayKeepsItsTime(t *testing.T) {
	// The attack is under way when the controller moves: it keeps its time.
	m := Modulator{Source: noteOnCC20, Dest: ModDestVolAttack, Amount: 4800}
	e := noteOnEngine(dynamicRegion(DAHDSR{Attack: 0.1, Release: 0.05}, true, m), 0)
	e.noteOn(0, 69, 127)
	wtRender(e, 2205) // 0.05 s.
	e.params[0].cc[20] = 127
	l, rr := wtRender(e, 2205)
	near(t, "gain at the end of the attack", wtGain(l, rr, 2204), 1, 0.03)
}

func TestAmpegDynamicRelease(t *testing.T) {
	m := Modulator{Source: noteOnCC20, Dest: ModDestVolRelease, Amount: -4800}
	for _, tc := range []struct {
		dynamic bool
		want    float64 // seconds until the voice ends.
	}{{false, 0.4}, {true, 0.1}} {
		e := noteOnEngine(dynamicRegion(DAHDSR{Release: 0.4}, tc.dynamic, m), 0)
		e.noteOn(0, 69, 127)
		wtRender(e, 2000)
		e.params[0].cc[20] = 64
		wtRender(e, 2000)
		e.noteOff(0, 69)
		n := 0
		for e.active() && n < 3*wtTestRate {
			wtRender(e, wtControl)
			n += wtControl
		}
		near(t, "release length", float64(n)/wtTestRate, tc.want, 0.02)
	}
}

func TestNoteOnModulationDoesNotAllocate(t *testing.T) {
	e := noteOnBenchEngine(32)
	l, r := make([]float32, 512), make([]float32, 512)
	e.render(l, r)
	if n := testing.AllocsPerRun(20, func() { e.render(l, r) }); n != 0 {
		t.Errorf("render allocates %v times per call, want 0", n)
	}
}

// noteOnBenchEngine plays n notes of a region that uses the note on
// destinations and a dynamic envelope.
func noteOnBenchEngine(n int) *wtEngine {
	r := lfoRegion(wtSine441, []RegionLFO{{Wave: LFOSine, Frequency: 5}},
		Modulator{Source: lfoSrc(0), Dest: ModDestPitch, Amount: 30},
		Modulator{Source: noteOnCC20, Dest: ModDestLFODelay, Amount: 0.1},
		Modulator{Source: noteOnCC20, Dest: ModDestLFOPhase, Amount: 0.5},
		Modulator{Source: noteOnCC20, Dest: ModDestEnvelopeTime, Amount: 0.1},
		Modulator{Source: noteOnCC20, Dest: ModDestVolSustain, Amount: 6},
		Modulator{Source: noteOnCC20, Dest: ModDestVolRelease, Amount: -600})
	r.DynamicVolumeEnvelope = true
	r.Envelopes = []RegionEnvelope{{Points: []EnvelopeSegment{{Time: 2, Level: 1}}, Sustain: 0}}
	r.VolumeEnvelope = DAHDSR{Attack: 0.01, Decay: 1, Sustain: 12, Release: 0.2}
	e := noteOnEngine(r, 64)
	for k := range n {
		e.noteOn(0, uint8(40+k), 100)
	}
	return e
}

func BenchmarkWavetableRenderNoteOn(b *testing.B) {
	e := noteOnBenchEngine(32)
	l, r := make([]float32, 512), make([]float32, 512)
	b.ReportAllocs()
	for b.Loop() {
		e.render(l, r)
	}
}
