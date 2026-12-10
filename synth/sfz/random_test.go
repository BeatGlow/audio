package sfz

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func TestDelayAndRandomOpcodes(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav delay=0.25 delay_random=0.5 pitch_random=30 amp_random=3 offset_random=40
<region> sample=a.wav
<region> sample=a.wav offset_random=1000 pitch_random=99999
<region> sample=a.wav delay_oncc1=0.5
`)
	r := rs[0]
	near(t, "Delay", r.Delay, 0.25)
	// amp_random: sfzformat.com gives only a unipolar range ("random
	// amplitude gain, in dB"). Design choice, spec silent: the draw adds
	// gain, from 0 up to the value (louder), not a cut.
	for _, tc := range []struct {
		name string
		got  synth.RandomRange
		hi   float64
	}{
		{"DelayRandom", r.DelayRandom, 0.5},
		{"PitchRandom", r.PitchRandom, 30},
		{"GainRandom", r.GainRandom, 3},
		{"StartRandom", r.StartRandom, 40},
	} {
		if tc.got.Lo != 0 || tc.got.Hi != tc.hi {
			t.Errorf("%s = %+v, want [0, %v]", tc.name, tc.got, tc.hi)
		}
	}
	if z := rs[1]; z.Delay != 0 || z.PitchRandom != (synth.RandomRange{}) || z.GainRandom != (synth.RandomRange{}) ||
		z.DelayRandom != (synth.RandomRange{}) || z.StartRandom != (synth.RandomRange{}) {
		t.Errorf("defaults are not zero: %+v", z)
	}
	// DESIGN clamp, the spec gives none: offset_random is limited to the
	// sample length (100 frames in this fixture). pitch_random at 9600 is
	// the range sfzformat.com gives (0 to 9600 cents).
	if rs[2].StartRandom.Hi != 100 || rs[2].PitchRandom.Hi != 9600 {
		t.Errorf("clamps: start %v, pitch %v", rs[2].StartRandom.Hi, rs[2].PitchRandom.Hi)
	}
	for _, n := range []string{"delay", "delay_random", "pitch_random", "amp_random", "offset_random"} {
		if info.Unsupported[n] != 0 {
			t.Errorf("%s reported unsupported", n)
		}
	}
	if info.Unsupported["delay_oncc1"] != 0 {
		t.Errorf("delay_oncc1 reported unsupported: %v", info.Unsupported)
	}
}

func TestGainCC(t *testing.T) {
	rs, info := regions(t, `<region> sample=a.wav gain_cc7=-12 gain_oncc8=6`)
	if m := find(t, rs[0], synth.ModDestAttenuation, synth.ModSourceCC, 7); m.Amount != 12 {
		t.Errorf("gain_cc7 amount %v, want 12", m.Amount)
	}
	if m := find(t, rs[0], synth.ModDestAttenuation, synth.ModSourceCC, 8); m.Amount != -6 {
		t.Errorf("gain_oncc8 amount %v, want -6", m.Amount)
	}
	if len(info.Unsupported) != 0 {
		t.Errorf("unsupported %v", info.Unsupported)
	}
}

// fadeDB is the attenuation the modulator adds at input i.
func fadeDB(m synth.Modulator, i int) float64 {
	return float64(m.Source.Table[i]) * m.Amount
}

func TestCrossfades(t *testing.T) {
	for _, tc := range []struct {
		name string
		sfz  string
		src  synth.ModSource
		cc   uint8
		in   bool
		// at are (input, gain) pairs of the modulator.
		at [][2]float64
	}{
		{"key in power", `xfin_lokey=40 xfin_hikey=60`, synth.ModSourceKey, 0, true,
			[][2]float64{{30, 0}, {40, 0}, {50, math.Sqrt(0.5)}, {60, 1}, {100, 1}}},
		{"key in gain", `xfin_lokey=c2 xfin_hikey=c3 xf_keycurve=gain`, synth.ModSourceKey, 0, true,
			[][2]float64{{36, 0}, {42, 0.5}, {48, 1}}},
		{"key out gain", `xfout_lokey=60 xfout_hikey=80 xf_keycurve=gain`, synth.ModSourceKey, 0, false,
			[][2]float64{{50, 1}, {60, 1}, {70, 0.5}, {80, 0}, {127, 0}}},
		{"vel in power", `xfin_lovel=20 xfin_hivel=100`, synth.ModSourceVelocity, 0, true,
			[][2]float64{{10, 0}, {60, math.Sqrt(0.5)}, {100, 1}}},
		{"vel out gain", `xfout_lovel=64 xfout_hivel=127 xf_velcurve=gain`, synth.ModSourceVelocity, 0, false,
			[][2]float64{{64, 1}, {127, 0}}},
		{"cc in", `xfin_locc11=0 xfin_hicc11=100 xf_cccurve=gain`, synth.ModSourceCC, 11, true,
			[][2]float64{{0, 0}, {50, 0.5}, {100, 1}, {127, 1}}},
		{"cc out power", `xfout_locc11=20 xfout_hicc11=120`, synth.ModSourceCC, 11, false,
			[][2]float64{{20, 1}, {70, math.Sqrt(0.5)}, {120, 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav "+tc.sfz)
			if len(info.Unsupported) != 0 || len(info.Invalid) != 0 {
				t.Errorf("unsupported %v invalid %v", info.Unsupported, info.Invalid)
			}
			m := find(t, rs[0], synth.ModDestAttenuation, tc.src, tc.cc)
			if len(m.Source.Table) != 128 {
				t.Fatalf("table has %d entries", len(m.Source.Table))
			}
			for _, a := range tc.at {
				// From the sfzformat.com crossfade pages: the gain fades
				// between 0 and 1, so the attenuation is -20*log10(gain),
				// with 100 dB (the silence floor) for gain 0.
				want := 100.0
				if a[1] > 0 {
					want = -20 * math.Log10(a[1])
				}
				if got := fadeDB(m, int(a[0])); math.Abs(got-want) > 0.01*math.Max(1, want) {
					t.Errorf("attenuation at %v = %.3f dB, want %.3f (gain %v)", a[0], got, want, a[1])
				}
			}
			for i := range m.Source.Table {
				if d := fadeDB(m, i); d < 0 || d > silenceDB+1e-6 {
					t.Fatalf("attenuation %v at %d out of range", d, i)
				}
			}
		})
	}
}

func TestCrossfadeDefaultsAddNothing(t *testing.T) {
	rs, info := regions(t, `<region> sample=a.wav xfin_lokey=60 xfin_hikey=60 xfout_lovel=100 xfout_hivel=50 xf_keycurve=gain`)
	for _, m := range rs[0].Modulators {
		if m.Dest == synth.ModDestAttenuation {
			t.Errorf("unexpected attenuation modulator %+v", m)
		}
	}
	if len(info.Unsupported) != 0 {
		t.Errorf("unsupported %v", info.Unsupported)
	}
	_, info = regions(t, `<region> sample=a.wav xf_keycurve=bogus`)
	if info.Invalid["xf_keycurve"] != 1 {
		t.Errorf("invalid: %v", info.Invalid)
	}
}
