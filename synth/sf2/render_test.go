package sf2

import (
	"bytes"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

// renderLevel loads bk, plays key 60 at the velocity after the controller
// messages (reverb and chorus sends at 0) and returns the power of the left
// channel from 0.3 to 0.6 s in dB.
func renderLevel(t *testing.T, bk tBank, vel uint8, ccs ...[2]uint8) float64 {
	t.Helper()
	const rate = 22050
	wt, _, err := LoadWithOptions(bytes.NewReader(bk.bytes()), LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := synth.NewRenderer[float32](audio.Format{
		RateHz: rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}, wt)
	if err != nil {
		t.Fatal(err)
	}
	msgs := []midi.Message{midi.NewControlChange(0, 91, 0), midi.NewControlChange(0, 93, 0)}
	for _, c := range ccs {
		msgs = append(msgs, midi.NewControlChange(0, midi.Controller(c[0]), c[1]))
	}
	for _, m := range append(msgs, midi.NewNoteOn(0, 60, vel)) {
		if err := s.Schedule(0, m); err != nil {
			t.Fatal(err)
		}
	}
	buf := audio.NewBuffer[float32](2, rate*6/10)
	if _, err := s.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	var sum float64
	x := buf[0][rate*3/10:]
	for _, v := range x {
		sum += float64(v) * float64(v)
	}
	return 10 * math.Log10(sum/float64(len(x)))
}

// loopedBank is simpleBank looping its sample, with the instrument
// modulators.
func loopedBank(imods ...tMod) tBank {
	bk := simpleBank([]tGen{g(genSampleModes, 1)})
	if imods != nil {
		bk.insts[0].mods = [][]tMod{imods}
	}
	return bk
}

// TestAttenuationModulators checks modulators on initialAttenuation, tag S
// (SoundFont 2.04). Section 9.5: an instrument modulator identical to a
// default one (8.4) replaces it, and its amount is in the units of the
// destination, cB. The default velocity modulator is concave over 960 cB
// (8.4.1); with 480 cB the attenuation at a velocity is half of the
// default's, -5.95 dB at 64 and -11.97 dB at 32 re 127 (FluidSynth -6.0
// and -12.0). A controller to initialAttenuation 600 cB, linear, at 127 is
// 600*127/128 cB, -59.53 dB (FluidSynth -59.5 with CC 1; CC 74 here keeps
// the default mod wheel vibrato out of the level).
func TestAttenuationModulators(t *testing.T) {
	velDefault := tMod{src: srcVelNeg, dest: genInitialAttenuation, amount: 480}
	bk := loopedBank(velDefault)
	full := renderLevel(t, bk, 127)
	for _, c := range []struct {
		vel  uint8
		want float64
	}{{64, 20 * math.Log10(64.0/127)}, {32, 20 * math.Log10(32.0/127)}} {
		if got := renderLevel(t, bk, c.vel) - full; math.Abs(got-c.want) > 0.05 {
			t.Errorf("velocity %d with the default replaced by 480 cB: %.2f dB, want %.2f", c.vel, got, c.want)
		}
	}
	bk = loopedBank(tMod{src: srcCC74, dest: genInitialAttenuation, amount: 600})
	got := renderLevel(t, bk, 127, [2]uint8{74, 127}) - renderLevel(t, bk, 127, [2]uint8{74, 0})
	if want := -60 * 127.0 / 128; math.Abs(got-want) > 0.05 {
		t.Errorf("CC 1 to attenuation 600 cB at 127: %.2f dB, want %.2f", got, want)
	}
}

// TestModEnvConvexAttack sweeps the pitch with modEnvToPitch 1200 cents
// over a 1 s attackModEnv. Tag S: generator 26 says "the attack is
// convex", and section 8.2.1 defines the convex curve as the concave one
// (8.4.1, 40/96 log10 over 960 cB) with its ends reversed, so the pitch at
// 0.25, 0.5 and 0.75 of the attack is 1200 (1 + (40/96) log10 x): 899,
// 1049 and 1137 cents. FluidSynth renders 897, 1048 and 1136.
func TestModEnvConvexAttack(t *testing.T) {
	const rate, period = 22050, 50 // 441 Hz at key 60.
	d := make([]int16, rate)
	for i := range d {
		d[i] = int16(16000 * math.Sin(2*math.Pi*float64(i)/period))
	}
	bk := simpleBank([]tGen{g(genSampleModes, 1), g(genModEnvToPitch, 1200), g(genAttackModEnv, 0), g(genHoldModEnv, 0)})
	bk.samples = []tSample{{name: "sine", data: d, rate: rate, pitch: 60, loopStart: 0, loopEnd: rate}}
	wt, _, err := LoadWithOptions(bytes.NewReader(bk.bytes()), LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := synth.NewRenderer[float32](audio.Format{
		RateHz: rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}, wt)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []midi.Message{midi.NewControlChange(0, 91, 0), midi.NewControlChange(0, 93, 0), midi.NewNoteOn(0, 60, 127)} {
		if err := s.Schedule(0, m); err != nil {
			t.Fatal(err)
		}
	}
	buf := audio.NewBuffer[float32](2, rate)
	if _, err := s.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	cents := func(at float64) float64 {
		x := buf[0][int((at-0.01)*rate):int((at+0.01)*rate)]
		var z []int
		for i := 0; i+1 < len(x); i++ {
			if x[i] < 0 && x[i+1] >= 0 {
				z = append(z, i)
			}
		}
		hz := rate * float64(len(z)-1) / float64(z[len(z)-1]-z[0])
		return 1200 * math.Log2(hz/(rate/period))
	}
	for _, c := range []struct{ at, want float64 }{{0.25, 899}, {0.5, 1049}, {0.75, 1137}} {
		if got := cents(c.at); math.Abs(got-c.want) > 15 {
			t.Errorf("at %.2f s: %.0f cents, want %.0f", c.at, got, c.want)
		}
	}
}

// A preset plays at the absolute level of FluidSynth 2.6.2 at its default
// synth.gain 0.2 (C: the specification sets no output level, so it matches
// the FluidSynth render). In FluidSynth renders with reverb and chorus off
// a looping sine of peak 0.5 at velocity 127 and the default CC7 is at
// -28.62 dBFS in each channel when centred and -25.61 dBFS panned hard left
// by the pan generator. The sine here has peak 16000/32768.
func TestAbsoluteLevelMatchesFluidSynth(t *testing.T) {
	const rate, period = 22050, 50
	d := make([]int16, rate)
	for i := range d {
		d[i] = int16(16000 * math.Sin(2*math.Pi*float64(i)/period))
	}
	sample := 20 * math.Log10(16000.0/32768/0.5)
	for _, c := range []struct {
		name string
		gens []tGen
		want float64
	}{
		{"centre", []tGen{g(genSampleModes, 1)}, -28.62},
		{"hard left", []tGen{g(genSampleModes, 1), g(genPan, -500)}, -25.61},
	} {
		bk := simpleBank(c.gens)
		bk.samples = []tSample{{name: "sine", data: d, rate: rate, pitch: 60, loopStart: 0, loopEnd: rate}}
		if got := renderLevel(t, bk, 127); math.Abs(got-(c.want+sample)) > 0.1 {
			t.Errorf("%s: left channel %.2f dBFS, want %.2f", c.name, got, c.want+sample)
		}
	}
}
