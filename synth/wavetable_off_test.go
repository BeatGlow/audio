package synth

import (
	"testing"

	"github.com/BeatGlow/audio"
)

// offHat plays a held note of a class 1 region on channel 0, cuts it with a
// second note of the class and returns the gain at each control tick after
// the cut, with the number of ticks until the engine is silent.
func offHat(r Region, ticks int) (gain []float64, silent int) {
	r.ExclusiveClass = 1
	r.KeyLo, r.KeyHi = 0, 45
	// The cutter is a silent region of the same class, so that only the
	// first voice is measured.
	cut := wtTestRegion(wtConstant)
	cut.KeyLo, cut.KeyHi, cut.ExclusiveClass = 46, 46, 1
	cut.Attenuation = 144
	e := wtTestEngine(modTable(r, cut))
	e.noteOn(0, 42, 127)
	wtRender(e, 10*wtControl)
	e.noteOn(0, 46, 127)
	silent = -1
	for i := 0; i < ticks; i++ {
		l, rr := wtRender(e, wtControl)
		gain = append(gain, wtGain(l, rr, wtControl-1))
		if silent < 0 && gain[i] < 1e-3 {
			silent = i
		}
	}
	return gain, silent
}

func TestOffMode(t *testing.T) {
	tick := float64(wtControl) / wtTestRate
	cases := []struct {
		name         string
		mode         OffMode
		release, off float64
		lo, hi       float64 // seconds until silent.
	}{
		{"fast ignores the release", OffModeFast, 0.5, 0, 0, 0.012},
		// The documented law is 100 dB over the time, so the gain is -60 dB
		// (1e-3, the "silent" level here) at 0.6 of the time:
		// 0.6*0.2 = 0.12 s, 0.6*0.1 = 0.06 s, and 0.6*0.2 = 0.12 s for an
		// off_time of 0.2 whatever the release. A release taken as the
		// time to -60 dB would end at 0.2 s and fail.
		{"normal follows the release", OffModeNormal, 0.2, 0, 0.12 - tick, 0.12 + tick},
		{"time uses off_time", OffModeTime, 0.5, 0.1, 0.06 - tick, 0.06 + tick},
		{"time longer than release", OffModeTime, 0.02, 0.2, 0.12 - tick, 0.12 + tick},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := wtTestRegion(wtConstant)
			r.VolumeEnvelope.Release = tc.release
			r.OffMode, r.OffTime = tc.mode, tc.off
			_, silent := offHat(r, int(0.4*wtTestRate)/wtControl)
			got := float64(silent) * tick
			if silent < 0 || got < tc.lo || got > tc.hi {
				t.Errorf("silent after %.3f s, want %.3f to %.3f", got, tc.lo, tc.hi)
			}
		})
	}
}

func TestOffModeAmplitudeEnvelope(t *testing.T) {
	cases := []struct {
		name   string
		mode   OffMode
		off    float64
		lo, hi float64
	}{
		{"fast", OffModeFast, 0, 0, 0.012},
		// Design choice, spec silent: an amplitude egN fades linearly in
		// amplitude, as its own segments do, so the off_time fade of 0.1 s
		// falls under 1e-3 at 0.0999 s (not the 0.06 s of the 100 dB law of
		// the plain volume envelope). The envelope's own release stage is
		// linear over 0.2 s, so it falls under 1e-3 at 0.1998 s.
		{"time", OffModeTime, 0.1, 0.1 - 3e-3, 0.1 + 3e-3},
		{"normal uses the envelope release", OffModeNormal, 0, 0.2 - 3e-3, 0.2 + 3e-3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := RegionEnvelope{Amplitude: true, Sustain: 1, Points: []EnvelopeSegment{
				{Time: 0, Level: 1}, {Time: 0.2, Level: 1}, {Time: 0.2, Level: 0}}}
			r := wtTestRegion(wtConstant)
			r.Envelopes = []RegionEnvelope{env}
			r.OffMode, r.OffTime = tc.mode, tc.off
			_, silent := offHat(r, int(0.5*wtTestRate)/wtControl)
			got := float64(silent) * float64(wtControl) / wtTestRate
			if silent < 0 || got < tc.lo || got > tc.hi {
				t.Errorf("silent after %.3f s, want %.3f to %.3f", got, tc.lo, tc.hi)
			}
		})
	}
}

func TestPresetControllers(t *testing.T) {
	p0 := wtTestPreset(wtTestRegion(wtConstant))
	p0.Controllers = []ControllerValue{{Controller: 1, Value: 1}, {Controller: 7, Value: 64.0 / 127}, {Controller: 74, Value: 0.5}, {Controller: 11, Value: 0}}
	p1 := wtTestPreset(wtTestRegion(wtConstant))
	p1.Program = 1
	p1.Controllers = []ControllerValue{{Controller: 74, Value: 1}}
	p2 := wtTestPreset(wtTestRegion(wtConstant))
	p2.Program = 2
	w := wtTestTable(p0, p1, p2)

	format := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	s, err := NewRenderer[float32](format, w)
	if err != nil {
		t.Fatal(err)
	}
	e := s.engine.(*wtEngine)
	got := func(cc int) uint8 { return e.params[0].cc[cc] }
	check := func(step string, want map[int]uint8) {
		t.Helper()
		for cc, v := range want {
			if got(cc) != v {
				t.Errorf("%s: cc%d = %d, want %d", step, cc, got(cc), v)
			}
		}
	}
	check("initial program", map[int]uint8{1: 127, 7: 64, 74: 64, 11: 0})
	if e.params[0].volume != 64 || e.params[0].modulation != 127 || e.params[0].expression != 0 {
		t.Errorf("named params not set: %+v", e.params[0])
	}
	if e.params[3].cc[74] != 64 {
		t.Errorf("channel 3 did not get the initial program values")
	}

	s.apply(program(0, 1))
	check("program 1", map[int]uint8{74: 127, 1: 127, 7: 64}) // controllers it does not name stay.
	s.apply(program(0, 2))
	check("program 2 names none", map[int]uint8{74: 127})

	s.apply(cc(0, 7, 90))
	s.apply(cc(0, 1, 20))
	s.apply(program(0, 0))
	check("back to program 0", map[int]uint8{1: 127, 7: 64, 74: 64})

	// Reset all controllers restores the values it resets and leaves volume.
	s.apply(cc(0, 7, 90))
	s.apply(cc(0, 74, 3))
	s.apply(cc(0, 121, 0))
	check("reset all controllers", map[int]uint8{1: 127, 11: 0, 7: 90, 74: 3})

	s.Reset()
	check("synth reset", map[int]uint8{1: 127, 7: 64, 74: 64})
}

func TestPresetControllersWithoutPresetValuesDoNothing(t *testing.T) {
	format := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	s, err := NewRenderer[float32](format, wtTestTable(wtTestPreset(wtTestRegion(wtConstant))))
	if err != nil {
		t.Fatal(err)
	}
	e := s.engine.(*wtEngine)
	if e.params[0] != defaultChannelParams {
		t.Errorf("params changed without set_cc: %+v", e.params[0])
	}
}

// BenchmarkWavetableOffModeCut measures retriggering an exclusive class,
// where each note cuts the one before it, per off mode.
func BenchmarkWavetableOffModeCut(b *testing.B) {
	for _, tc := range []struct {
		name string
		mode OffMode
	}{{"fast", OffModeFast}, {"normal", OffModeNormal}, {"time", OffModeTime}} {
		b.Run(tc.name, func(b *testing.B) {
			r := wtTestRegion(wtConstant)
			r.ExclusiveClass, r.OffMode, r.OffTime = 1, tc.mode, 0.02
			e := wtTestEngine(modTable(r))
			l, rr := make([]float32, 256), make([]float32, 256)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				e.noteOn(0, 60, 100)
				e.render(l, rr)
			}
		})
	}
}
