package synth

import (
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth/midi"
)

// modRig drives a wavetable through the public Renderer API, as a song does.
type modRig struct {
	t     testing.TB
	s     *Renderer[float32]
	frame int64
}

func newModRig(t testing.TB, w *Wavetable) *modRig {
	t.Helper()
	format := audio.Format{RateHz: wtTestRate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	s, err := NewRenderer[float32](format, w)
	if err != nil {
		t.Fatal(err)
	}
	m := &modRig{t: t, s: s}
	// These tests measure the dry voice; the General MIDI default reverb
	// send would add the reverb return to the levels.
	for ch := uint8(0); ch < 16; ch++ {
		m.send(midi.NewControlChange(ch, 91, 0))
	}
	return m
}

func (m *modRig) send(msg midi.Message) {
	m.t.Helper()
	if err := m.s.Schedule(m.frame, msg); err != nil {
		m.t.Fatal(err)
	}
}

func (m *modRig) read(n int) (l, r []float32) {
	m.t.Helper()
	buf := audio.Buffer[float32]{make([]float32, n), make([]float32, n)}
	if _, err := m.s.ReadFrames(buf); err != nil {
		m.t.Fatal(err)
	}
	m.frame += int64(n)
	return buf[0], buf[1]
}

// modBlockRMS is the RMS of one rendered block and returns its stereo RMS, which is the
// constant power gain times the RMS of the sample.
func modBlockRMS(l, r []float32) float64 {
	var s float64
	for i := range l {
		s += sq(float64(l[i])) + sq(float64(r[i]))
	}
	return math.Sqrt(s / float64(len(l)))
}

// modLevelOf plays one held note of a region at CC settings and returns the
// RMS of a block after the control ramps settled.
func modLevelOf(t *testing.T, w *Wavetable, vel uint8, ccs map[uint8]uint8) float64 {
	t.Helper()
	m := newModRig(t, w)
	for n, v := range ccs {
		m.send(midi.NewControlChange(0, midi.Controller(n), v))
	}
	m.send(midi.NewNoteOn(0, 69, vel))
	m.read(2000)
	l, r := m.read(4000)
	return modBlockRMS(l, r)
}

func modTable(rs ...Region) *Wavetable { return wtTestTable(wtTestPreset(rs...)) }

func modRegion(sample int, mods ...Modulator) Region {
	r := wtTestRegion(sample)
	r.Modulators = mods
	return r
}

func TestWavetableModulatorCurves(t *testing.T) {
	const amount = 20.0 // dB of attenuation at an input of 1.
	concave := func(x float64) float64 { return math.Min(-40.0/96*math.Log10(1-x), 1) }
	convex := func(x float64) float64 { return 1 - concave(1-x) }
	tableIn := make([]float32, 128)
	for i := range tableIn {
		tableIn[i] = 0.25
		if i >= 64 {
			tableIn[i] = 0.75
		}
	}
	for _, tc := range []struct {
		name string
		in   ModInput
		cc   uint8
		want float64 // the mapped input.
	}{
		{"linear 0", ModInput{}, 0, 0},
		{"linear 64", ModInput{}, 64, 0.5},
		{"linear 127", ModInput{}, 127, 127.0 / 128},
		{"linear negative 32", ModInput{Negative: true}, 32, 95.0 / 128},
		{"linear bipolar 0", ModInput{Bipolar: true}, 0, -1},
		{"linear bipolar 64", ModInput{Bipolar: true}, 64, 0},
		{"linear bipolar 96", ModInput{Bipolar: true}, 96, 0.5},
		{"linear bipolar negative 96", ModInput{Bipolar: true, Negative: true}, 96, 2*31.0/128 - 1},
		{"concave 32", ModInput{Curve: ModCurveConcave}, 32, concave(32.0 / 127)},
		{"concave 100", ModInput{Curve: ModCurveConcave}, 100, concave(100.0 / 127)},
		{"concave negative 100", ModInput{Curve: ModCurveConcave, Negative: true}, 100, concave(27.0 / 127)},
		{"convex 32", ModInput{Curve: ModCurveConvex}, 32, convex(32.0 / 127)},
		{"convex 100", ModInput{Curve: ModCurveConvex}, 100, convex(100.0 / 127)},
		{"switch below", ModInput{Curve: ModCurveSwitch}, 63, 0},
		{"switch at", ModInput{Curve: ModCurveSwitch}, 64, 1},
		{"switch negative", ModInput{Curve: ModCurveSwitch, Negative: true}, 100, 0},
		{"bipolar switch below", ModInput{Curve: ModCurveSwitch, Bipolar: true}, 10, -1},
		{"bipolar concave above", ModInput{Curve: ModCurveConcave, Bipolar: true}, 112, concave(0.75)},
		{"bipolar concave below", ModInput{Curve: ModCurveConcave, Bipolar: true}, 16, -concave(0.75)},
		{"bipolar convex above", ModInput{Curve: ModCurveConvex, Bipolar: true}, 112, convex(0.75)},
		{"table low", ModInput{Table: tableIn}, 10, 0.25},
		{"table high", ModInput{Table: tableIn}, 100, 0.75},
		{"table bipolar", ModInput{Table: tableIn, Bipolar: true}, 100, 0.5},
		{"table replaces curve", ModInput{Table: tableIn, Curve: ModCurveSwitch}, 10, 0.25},
		{"table negative", ModInput{Table: tableIn, Negative: true}, 10, 0.75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A base attenuation leaves room for a negative modulator output.
			base := wtTestRegion(wtConstant)
			base.Attenuation = 30
			ref := modLevelOf(t, wtTestTable(wtTestPreset(base)), 127, nil)
			r := base
			tc.in.Source, tc.in.CC = ModSourceCC, 20
			r.Modulators = []Modulator{{Source: tc.in, Dest: ModDestAttenuation, Amount: amount}}
			got := modLevelOf(t, modTable(r), 127, map[uint8]uint8{20: tc.cc}) / ref
			near(t, "level ratio", got, math.Pow(10, -amount*tc.want/20), 0.002)
		})
	}
}

func TestWavetableModulatorAmountSource(t *testing.T) {
	// The output is Amount times both inputs: CC 20 at 64 (0.5) and CC 21
	// at 96 (0.75) give 20 * 0.375 = 7.5 dB.
	base := wtTestRegion(wtConstant)
	ref := modLevelOf(t, modTable(base), 127, nil)
	r := base
	r.Modulators = []Modulator{{
		Source:       ModInput{Source: ModSourceCC, CC: 20},
		AmountSource: ModInput{Source: ModSourceCC, CC: 21},
		Dest:         ModDestAttenuation, Amount: 20,
	}}
	got := modLevelOf(t, modTable(r), 127, map[uint8]uint8{20: 64, 21: 96}) / ref
	near(t, "level ratio", got, math.Pow(10, -7.5/20), 0.002)
}

func TestWavetableModulatorsSum(t *testing.T) {
	base := wtTestRegion(wtConstant)
	ref := modLevelOf(t, modTable(base), 127, nil)
	r := base
	in := ModInput{Source: ModSourceCC, CC: 20}
	r.Modulators = []Modulator{
		{Source: in, Dest: ModDestAttenuation, Amount: 10},
		{Source: in, Dest: ModDestAttenuation, Amount: 6},
		{Source: in, Dest: ModDestPan, Amount: 0}, // no effect.
	}
	got := modLevelOf(t, modTable(r), 127, map[uint8]uint8{20: 64}) / ref
	near(t, "level ratio", got, math.Pow(10, -8.0/20), 0.002)
}

func TestWavetableModulatorPitch(t *testing.T) {
	// CC 20 adds up to 1200 cents, changing while the note holds.
	m := newModRig(t, modTable(modRegion(wtSine441, Modulator{
		Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestPitch, Amount: 1200,
	})))
	m.send(midi.NewNoteOn(0, 69, 127))
	m.read(1000)
	l, _ := m.read(20000)
	near(t, "frequency at cc 0", wtFrequency(l, wtTestRate), 441, 2)
	m.send(midi.NewControlChange(0, 20, 64))
	m.read(1000) // the pitch ramps for one control period.
	l, _ = m.read(20000)
	near(t, "frequency at cc 64", wtFrequency(l, wtTestRate), 441*math.Pow(2, 0.5), 4)
	m.send(midi.NewControlChange(0, 20, 0))
	m.read(1000)
	l, _ = m.read(20000)
	near(t, "frequency back at cc 0", wtFrequency(l, wtTestRate), 441, 2)
}

func TestWavetablePitchWheelAndBendRangeSources(t *testing.T) {
	// The wheel as a bipolar source: full up is about +1 octave here.
	m := newModRig(t, modTable(modRegion(wtSine441, Modulator{
		Source: ModInput{Source: ModSourcePitchWheel, Bipolar: true}, Dest: ModDestPitch, Amount: 1200,
	})))
	m.send(midi.NewNoteOn(0, 69, 127))
	m.read(1000)
	l, _ := m.read(20000)
	near(t, "frequency at center", wtFrequency(l, wtTestRate), 441, 2)
	m.send(midi.NewPitchBend(0, 0)) // down: -1 octave, and the default bend of -2 semitones.
	m.read(1000)
	l, _ = m.read(20000)
	near(t, "frequency at the bottom", wtFrequency(l, wtTestRate), 441*math.Pow(2, -1-2.0/12), 3)

	// The bend range source reads the RPN 0 range in semitones over 128.
	m = newModRig(t, modTable(modRegion(wtSine441, Modulator{
		Source: ModInput{Source: ModSourcePitchWheelSensitivity}, Dest: ModDestPitch, Amount: 1200,
	})))
	m.send(midi.NewNoteOn(0, 69, 127))
	m.read(1000)
	l, _ = m.read(20000)
	near(t, "frequency at range 2", wtFrequency(l, wtTestRate), 441*math.Pow(2, 2.0/128), 1)
}

func TestWavetablePressureModulators(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source ModSource
		send   func(m *modRig, key uint8)
	}{
		{"channel pressure", ModSourceChannelPressure, func(m *modRig, _ uint8) { m.send(midi.NewChannelPressure(0, 64)) }},
		{"poly pressure", ModSourcePolyPressure, func(m *modRig, key uint8) { m.send(midi.NewPolyPressure(0, key, 64)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := modRegion(wtConstant, Modulator{Source: ModInput{Source: tc.source}, Dest: ModDestAttenuation, Amount: 20})
			r.Attenuation = 0
			m := newModRig(t, modTable(r))
			m.send(midi.NewNoteOn(0, 69, 127))
			m.read(2000)
			l, rr := m.read(2000)
			before := modBlockRMS(l, rr)
			tc.send(m, 69)
			m.read(1000)
			l, rr = m.read(2000)
			near(t, "level ratio", modBlockRMS(l, rr)/before, math.Pow(10, -10.0/20), 0.002)

			if tc.source != ModSourcePolyPressure {
				return
			}
			// The pressure of another key does not reach this voice.
			m = newModRig(t, modTable(r))
			m.send(midi.NewNoteOn(0, 69, 127))
			m.read(2000)
			l, rr = m.read(2000)
			before = modBlockRMS(l, rr)
			tc.send(m, 70)
			m.read(1000)
			l, rr = m.read(2000)
			near(t, "level ratio of an unrelated key", modBlockRMS(l, rr)/before, 1, 0.001)
		})
	}
}

func TestWavetableModulatedVelocityFilter(t *testing.T) {
	// A sine at 4410 Hz through a 1 kHz lowpass: the cutoff, not the gain,
	// decides the level.
	filtered := func() Region {
		r := wtTestRegion(wtSine4410)
		r.FilterCutoff = 1000
		return r
	}
	brightness := func(r Region, vel uint8) float64 {
		return modLevelOf(t, modTable(r), vel, nil)
	}
	plain := filtered()
	moded := filtered()
	moded.Modulators = []Modulator{{Source: ModInput{Source: ModSourceVelocity}, Dest: ModDestFilterCutoff, Amount: 4800}}
	// Without the modulator the engine's default velocity gain and cutoff apply.
	// The gain of the default curve is divided out.
	gain := sq(127.0 / 64)
	plainRatio := brightness(plain, 127) / brightness(plain, 64) / gain
	modedRatio := brightness(moded, 127) / brightness(moded, 64) / gain
	if modedRatio < plainRatio*1.2 {
		t.Errorf("velocity to cutoff: level ratio %.2f, want clearly above the default %.2f", modedRatio, plainRatio)
	}

	// A velocity table with NoDefaultVelocity: level does not follow the
	// default curve, and the table opens the filter from velocity 64.
	table := make([]float32, 128)
	for i := 64; i < 128; i++ {
		table[i] = 1
	}
	own := filtered()
	own.FilterCutoff = 400
	own.NoDefaultVelocity = true
	own.Modulators = []Modulator{{Source: ModInput{Source: ModSourceVelocity, Table: table}, Dest: ModDestFilterCutoff, Amount: 4800}}
	hi, lo := brightness(own, 100), brightness(own, 30)
	if hi < 10*lo {
		t.Errorf("velocity table to cutoff: level %.4f at 100 against %.4f at 30, want a large gap", hi, lo)
	}
}

func TestWavetableNoDefaultVelocity(t *testing.T) {
	r := wtTestRegion(wtConstant)
	lo, hi := modLevelOf(t, modTable(r), 32, nil), modLevelOf(t, modTable(r), 127, nil)
	near(t, "default level ratio", lo/hi, sq(32.0/127), 0.001)

	r.NoDefaultVelocity = true
	r.Attenuation = 6
	lo, hi = modLevelOf(t, modTable(r), 32, nil), modLevelOf(t, modTable(r), 127, nil)
	near(t, "level ratio without the default curve", lo/hi, 1, 0.001)
	near(t, "region attenuation still applies", hi/modLevelOf(t, modTable(wtTestRegion(wtConstant)), 127, nil), math.Pow(10, -6.0/20), 0.001)

	// The default curve as a modulator (concave, negative, 96 dB) matches
	// the built-in one.
	r.Attenuation = 0
	r.Modulators = []Modulator{{
		Source: ModInput{Source: ModSourceVelocity, Curve: ModCurveConcave, Negative: true},
		Dest:   ModDestAttenuation, Amount: 96,
	}}
	lo, hi = modLevelOf(t, modTable(r), 32, nil), modLevelOf(t, modTable(r), 127, nil)
	near(t, "level ratio of the modulator curve", lo/hi, sq(32.0/127), 0.002)
}

func TestWavetableNoteOnDestinations(t *testing.T) {
	t.Run("attack", func(t *testing.T) {
		r := modRegion(wtConstant, Modulator{
			Source: ModInput{Source: ModSourceVelocity}, Dest: ModDestVolAttack, Amount: 2400,
		})
		r.VolumeEnvelope.Attack = 0.05
		r.NoDefaultVelocity = true
		gains := func(vel uint8) (early, late float64) {
			m := newModRig(t, modTable(r))
			m.send(midi.NewNoteOn(0, 69, vel))
			l, rr := m.read(wtTestRate / 2)
			at := func(sec float64) float64 { return wtGain(l, rr, int(sec*wtTestRate)) }
			return at(0.1), at(0.45)
		}
		// Velocity 127 scales the attack by 2^(2*127/128): about 0.199 s.
		e, l := gains(127)
		near(t, "gain at 0.1 s of the slow attack", e/l, 0.1/(0.05*math.Pow(2, 2*127.0/128)), 0.01)
		// Velocity 1 hardly changes it: full at 0.1 s.
		e, l = gains(1)
		near(t, "gain at 0.1 s of the short attack", e/l, 1, 0.001)
	})
	t.Run("sustain", func(t *testing.T) {
		r := modRegion(wtConstant, Modulator{
			Source: ModInput{Source: ModSourceKey}, Dest: ModDestVolSustain, Amount: 20,
		})
		r.NoDefaultVelocity = true
		r.VolumeEnvelope.Decay = 0.05
		base := r
		base.Modulators = nil
		base.VolumeEnvelope.Sustain = 0
		// Key 64 over 128 adds 10 dB of attenuation to the sustain.
		m := newModRig(t, modTable(r))
		m.send(midi.NewNoteOn(0, 64, 100))
		m.read(wtTestRate / 4)
		l, rr := m.read(2000)
		m2 := newModRig(t, modTable(base))
		m2.send(midi.NewNoteOn(0, 64, 100))
		m2.read(wtTestRate / 4)
		l2, r2 := m2.read(2000)
		near(t, "sustain level", modBlockRMS(l, rr)/modBlockRMS(l2, r2), math.Pow(10, -10.0/20), 0.001)
	})
	t.Run("sample start", func(t *testing.T) {
		w := modTable(modRegion(0, Modulator{
			Source: ModInput{Source: ModSourceVelocity, Curve: ModCurveSwitch}, Dest: ModDestSampleStart, Amount: 600,
		}))
		w.Samples[0].Data = make([]float32, 2000)
		for i := 500; i < len(w.Samples[0].Data); i++ {
			w.Samples[0].Data[i] = 1
		}
		w.Presets[0].Regions[0].Loop = RegionLoopNone
		w.Presets[0].Regions[0].End = 2000
		first := func(vel uint8) float64 {
			m := newModRig(t, w)
			m.send(midi.NewNoteOn(0, 69, vel))
			l, rr := m.read(100)
			return modBlockRMS(l, rr)
		}
		if got := first(30); got != 0 {
			t.Errorf("first frames below the switch = %v, want silence from the sample start", got)
		}
		if got := first(100); got == 0 {
			t.Error("first frames above the switch are silent, want the start moved past the silence")
		}
	})
}

func TestWavetableModulatedPanAndSends(t *testing.T) {
	r := modRegion(wtConstant,
		Modulator{Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestPan, Amount: 1},
		Modulator{Source: ModInput{Source: ModSourceCC, CC: 21}, Dest: ModDestReverbSend, Amount: 0.5},
		Modulator{Source: ModInput{Source: ModSourceVelocity}, Dest: ModDestChorusSend, Amount: 0.25},
	)
	e := wtTestEngine(modTable(r))
	e.noteOn(0, 69, 127)
	l, rr := wtRender(e, 2000)
	if d := math.Abs(float64(l[1999] - rr[1999])); d > 1e-4 {
		t.Errorf("centered voice: channels differ by %v", d)
	}
	p := e.params[0]
	p.cc[20], p.cc[21] = 127, 64
	e.setChannel(0, p)
	l, rr = wtRender(e, 2000)
	if rr[1999] <= 5*l[1999] {
		t.Errorf("pan modulator: left %v right %v, want mostly right", l[1999], rr[1999])
	}
	v := &e.voices[0]
	near(t, "reverb send", v.reverbMod, 0.25, 1e-9)
	near(t, "chorus send", v.chorusMod, 0.25*127/128, 1e-9)
}

func TestWavetableModulatedFilterQAndLFOFrequency(t *testing.T) {
	// Q from a controller peaks the filter at its cutoff.
	r := modRegion(wtSine441, Modulator{Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestFilterQ, Amount: 24})
	r.FilterCutoff = 441
	lo := modLevelOf(t, modTable(r), 127, nil)
	hi := modLevelOf(t, modTable(r), 127, map[uint8]uint8{20: 127})
	if hi < 5*lo {
		t.Errorf("resonance at the cutoff: %.3f against %.3f, want a clear peak", hi, lo)
	}

	// A vibrato LFO frequency modulator: depth from a fixed amount, the
	// pitch swings at the modulated rate.
	v := modRegion(wtSine441, Modulator{Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestVibLFOFrequency, Amount: 2400})
	v.VibLFOToPitch = 1200
	e := wtTestEngine(modTable(v))
	p := e.params[0]
	p.cc[20] = 127
	e.setChannel(0, p)
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, wtTestRate)
	// 0 cents is 8.18 Hz and +2400 cents * 127/128 is 4x: the swing makes
	// the zero crossing spacing vary; check it is not the steady 441 Hz.
	steady := wtFrequency(l[100:200], wtTestRate)
	if math.IsNaN(steady) {
		t.Fatal("no signal")
	}
	var minHz, maxHz = math.Inf(1), 0.0
	for i := 0; i+500 <= len(l); i += 250 {
		f := wtFrequency(l[i:i+500], wtTestRate)
		if f > 0 {
			minHz, maxHz = math.Min(minHz, f), math.Max(maxHz, f)
		}
	}
	if maxHz < 1.5*minHz {
		t.Errorf("vibrato swing %.0f to %.0f Hz, want a wide swing", minHz, maxHz)
	}
}

// modGoldenScenario renders two regions through the MIDI path and returns
// the interleaved stereo output.
func modGoldenScenario(t testing.TB, mods []Modulator) []float32 {
	a := wtTestRegion(wtSine441)
	a.FilterCutoff, a.FilterQ = 3000, 6
	a.VibratoLFO = LFO{Delay: 0.02, Frequency: 5}
	a.VibLFOToPitch = 30
	a.ModulationLFO = LFO{Frequency: 3}
	a.ModLFOToPitch, a.ModLFOToFilter, a.ModLFOToVolume = 20, 600, 2
	a.ModulationEnvelope = DAHDSR{Attack: 0.05, Decay: 0.3, Sustain: 0.4, Release: 0.1}
	a.ModEnvToFilter, a.ModEnvToPitch = 1500, 40
	a.VolumeEnvelope = DAHDSR{Delay: 0.01, Attack: 0.03, Hold: 0.05, Decay: 0.4, Sustain: 12, Release: 0.2}
	a.Pan, a.Attenuation = 0.3, 3
	a.Modulators = mods
	b := wtTestRegion(wtSine4410)
	b.KeyLo, b.KeyHi = 60, 127
	b.Pan = -0.6
	b.Modulators = mods
	m := newModRig(t, wtTestTable(wtTestPreset(a, b)))
	var out []float32
	chunk := func(n int) {
		l, r := m.read(n)
		for i := range l {
			out = append(out, l[i], r[i])
		}
	}
	m.send(midi.NewNoteOn(0, 64, 90))
	chunk(5000)
	m.send(midi.NewNoteOn(0, 67, 50))
	m.send(midi.NewControlChange(0, 1, 90))
	chunk(7000)
	m.send(midi.NewPitchBend(0, 12000))
	m.send(midi.NewControlChange(0, 10, 20))
	m.send(midi.NewControlChange(0, 7, 70))
	chunk(9000)
	m.send(midi.NewNoteOff(0, 64, 0))
	chunk(9000)
	m.send(midi.NewNoteOff(0, 67, 0))
	chunk(12000)
	return out
}

func TestWavetableNoModulatorsGolden(t *testing.T) {
	// Regions without modulators render as before the modulators landed.
	// Golden values from our own output, a regression guard only.
	plain := modGoldenScenario(t, nil)
	checkRMS(t, plain, []float64{
		0.0550337493, 0.0529896895, 0.0357293309, 0.0257847881,
		0.00850093738, 0.00649503459, 3.59895755e-05, 4.6601199e-08,
	})
	// Modulators that name no valid destination, or no source, change nothing.
	idle := []Modulator{
		{Source: ModInput{Source: ModSourceCC, CC: 1}, Dest: ModDestNone, Amount: 100},
		{Dest: ModDestPitch, Amount: 100},
	}
	if !slices.Equal(modGoldenScenario(t, idle), plain) {
		t.Error("inert modulators changed the render")
	}
}

func modLoadedEngine(mods []Modulator) *wtEngine {
	r := wtTestRegion(wtSine441)
	r.FilterCutoff, r.FilterQ = 3000, 3
	r.VibratoLFO = LFO{Frequency: 5}
	r.VibLFOToPitch = 20
	r.Modulators = mods
	e := wtTestEngine(modTable(r))
	p := e.params[0]
	p.cc[20] = 90
	p.pressure = 40
	e.setChannel(0, p)
	for k := 0; k < 32; k++ {
		e.noteOn(0, uint8(40+k), 100)
	}
	return e
}

var modControllerMods = []Modulator{
	{Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestPitch, Amount: 100},
	{Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestFilterCutoff, Amount: 1200},
	{Source: ModInput{Source: ModSourceChannelPressure}, Dest: ModDestAttenuation, Amount: 6},
	{Source: ModInput{Source: ModSourcePolyPressure}, Dest: ModDestPan, Amount: 0.5},
	{Source: ModInput{Source: ModSourceCC, CC: 20}, Dest: ModDestVibLFOFrequency, Amount: 600},
	{Source: ModInput{Source: ModSourceVelocity}, Dest: ModDestReverbSend, Amount: 0.5},
}

func TestWavetableModulatedRenderDoesNotAllocate(t *testing.T) {
	e := modLoadedEngine(modControllerMods)
	l, r := make([]float32, 512), make([]float32, 512)
	e.render(l, r)
	if n := testing.AllocsPerRun(20, func() { e.render(l, r) }); n != 0 {
		t.Errorf("render allocates %v times per call, want 0", n)
	}
}

func BenchmarkWavetableRender32Voices(b *testing.B) {
	for _, tc := range []struct {
		name string
		mods []Modulator
	}{{"plain", nil}, {"controller modulators", modControllerMods}} {
		b.Run(tc.name, func(b *testing.B) {
			e := modLoadedEngine(tc.mods)
			l, r := make([]float32, 512), make([]float32, 512)
			b.ReportAllocs()
			for b.Loop() {
				e.render(l, r)
			}
		})
	}
}

// BenchmarkWavetableTick measures the control-rate path alone: tick of 32
// voices, one control period after another.
func BenchmarkWavetableTick(b *testing.B) {
	for _, tc := range []struct {
		name string
		mods []Modulator
	}{{"plain", nil}, {"controller modulators", modControllerMods}} {
		b.Run(tc.name, func(b *testing.B) {
			e := modLoadedEngine(tc.mods)
			p := e.params[0]
			var pos int64
			for b.Loop() {
				pos += wtControl
				for i := range e.voices {
					if v := &e.voices[i]; v.used {
						v.tick(&p, pos)
					}
				}
			}
		})
	}
}
