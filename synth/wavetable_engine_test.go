package synth

import (
	"fmt"
	"math"
	"testing"
	"time"
)

const wtTestRate = 44100

// Sample indexes of wtTestTable.
const (
	wtSine441  = iota // 100 frames per cycle: 441 Hz at 44100 Hz.
	wtSine4410        // 10 frames per cycle.
	wtConstant        // all ones, so the output is the gain.
)

func wtTestTable(presets ...Preset) *Wavetable {
	sine := func(period int) []float32 {
		d := make([]float32, 4000)
		for i := range d {
			d[i] = float32(math.Sin(2 * math.Pi * float64(i) / float64(period)))
		}
		return d
	}
	one := make([]float32, 4000)
	for i := range one {
		one[i] = 1
	}
	return &Wavetable{
		Name:    "test",
		Presets: presets,
		Samples: []SampleData{
			{Name: "sine441", Data: sine(100), RateHz: wtTestRate},
			{Name: "sine4410", Data: sine(10), RateHz: wtTestRate},
			{Name: "one", Data: one, RateHz: wtTestRate},
		},
	}
}

// wtTestRegion plays sample at key 69 as recorded, looping continuously
// over frames 1000 to 3000, which hold whole cycles of both sines.
func wtTestRegion(sample int) Region {
	return Region{
		KeyLo: 0, KeyHi: 127, VelLo: 1, VelHi: 127,
		Sample: sample, RootKey: 69, ScaleTuning: 100,
		FixedKey: -1, FixedVelocity: -1,
		Loop: RegionLoopContinuous, LoopStart: 1000, LoopEnd: 3000,
		VolumeEnvelope: DAHDSR{Release: 0.05},
	}
}

func wtTestPreset(rs ...Region) Preset { return Preset{Name: "p", Regions: rs} }

func wtTestEngine(w *Wavetable) *wtEngine {
	e := newWavetableEngine(w, wtTestRate)
	e.gain = 1 // the tests state levels without the master gain.
	for ch := range e.params {
		e.params[ch] = channelParams{volume: 127, expression: 127, pan: 64}
	}
	return e
}

func wtRender(e *wtEngine, n int) (l, r []float32) {
	l, r = make([]float32, n), make([]float32, n)
	e.render(l, r)
	return l, r
}

// wtGain is the constant-power magnitude of a frame: the voice gain for a
// sample of ones, whatever the pan.
func wtGain(l, r []float32, i int) float64 { return math.Hypot(float64(l[i]), float64(r[i])) }

func wtRMS(x []float32) float64 {
	var s float64
	for _, v := range x {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(len(x)))
}

// wtFrequency measures the frequency from the upward zero crossings.
func wtFrequency(x []float32, rate float64) float64 {
	var first, last float64
	n := 0
	for i := 1; i < len(x); i++ {
		if x[i-1] < 0 && x[i] >= 0 {
			pos := float64(i-1) + float64(-x[i-1])/float64(x[i]-x[i-1])
			if n == 0 {
				first = pos
			}
			last = pos
			n++
		}
	}
	if n < 2 {
		return 0
	}
	return float64(n-1) / (last - first) * rate
}

// sq returns x squared.
func sq(x float64) float64 { return x * x }

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.5f, want %.5f +-%.5f", what, got, want, tol)
	}
}

func TestWavetablePitch(t *testing.T) {
	for _, tc := range []struct {
		key  uint8
		want float64
	}{{69, 441}, {81, 882}, {57, 220.5}} {
		e := wtTestEngine(wtTestTable(wtTestPreset(wtTestRegion(wtSine441))))
		e.noteOn(0, tc.key, 127)
		l, _ := wtRender(e, 22050)
		got := wtFrequency(l[2000:], wtTestRate)
		near(t, "frequency of key", got, tc.want, tc.want*0.003)
	}
}

func TestWavetablePitchBendAndTune(t *testing.T) {
	r := wtTestRegion(wtSine441)
	r.Tune = 1200 // an octave up.
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	p := e.params[0]
	p.bend = -12
	e.setChannel(0, p)
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, 22050)
	near(t, "frequency", wtFrequency(l[2000:], wtTestRate), 441, 2)
}

func TestWavetableLoopContinuity(t *testing.T) {
	for _, key := range []uint8{69, 70, 76} { // root, a fractional ratio and a fifth.
		e := wtTestEngine(wtTestTable(wtTestPreset(wtTestRegion(wtSine441))))
		e.noteOn(0, key, 127)
		l, _ := wtRender(e, 40000) // many passes over the loop.
		if !e.active() {
			t.Fatalf("key %d: the looped voice ended", key)
		}
		// The largest step of the sine at this pitch and a gain of 0.707.
		limit := 0.707 * 2 * math.Pi / 100 * math.Pow(2, float64(key-69)/12) * 1.1
		worst := 0.0
		for i := 1; i < len(l); i++ {
			worst = math.Max(worst, math.Abs(float64(l[i]-l[i-1])))
		}
		if worst > limit {
			t.Errorf("key %d: largest step %.4f exceeds %.4f: a gap at the loop point", key, worst, limit)
		}
		if rms := wtRMS(l[len(l)-4000:]); rms < 0.4 {
			t.Errorf("key %d: rms at the end %.3f, the loop faded", key, rms)
		}
	}
}

func TestWavetableNoLoopEnds(t *testing.T) {
	r := wtTestRegion(wtSine441)
	r.Loop = RegionLoopNone
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 81, 127) // an octave up: 2000 frames.
	l, _ := wtRender(e, 1900)
	if !e.active() || wtRMS(l[1000:]) < 0.3 {
		t.Fatalf("voice ended early or is silent")
	}
	wtRender(e, 400)
	if e.active() {
		t.Error("voice still active after the sample end")
	}
}

func TestWavetableSustainLoopPlaysOut(t *testing.T) {
	r := wtTestRegion(wtSine441)
	r.Loop = RegionLoopSustain
	r.LoopStart, r.LoopEnd = 1000, 2000
	r.VolumeEnvelope.Release = 1 // the sample end, not the release, ends the voice.
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, 20000)
	if wtRMS(l[16000:]) < 0.4 {
		t.Fatal("the sustain loop did not hold the note")
	}
	e.noteOff(0, 69)
	l, _ = wtRender(e, 4300)
	if e.active() {
		t.Error("voice still active: the sample did not play out after release")
	}
	if wtRMS(l[:800]) < 0.35 {
		t.Error("the sound stopped at note off instead of playing out")
	}
	last := 0
	for i := range l {
		if math.Abs(float64(l[i])) > 1e-4 {
			last = i
		}
	}
	if last < 1500 || last > 4100 {
		t.Errorf("sound ended %d frames after note off, want between 1500 and 4100", last)
	}
}

func TestWavetableEnvelope(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r.VolumeEnvelope = DAHDSR{Attack: 0.1, Hold: 0.1, Decay: 0.5, Sustain: 20, Release: 1}
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, rr := wtRender(e, 22050)
	at := func(sec float64) float64 { return wtGain(l, rr, int(sec*wtTestRate)) }
	near(t, "mid attack", at(0.05), 0.5, 0.01)
	near(t, "peak", at(0.1), 1, 0.01)
	near(t, "hold", at(0.15), 1, 0.01)
	near(t, "decay at 10 dB", at(0.25), math.Pow(10, -10.0/20), 0.01)
	near(t, "sustain at 20 dB", at(0.4), 0.1, 0.003)
	near(t, "sustain later", at(0.49), 0.1, 0.003)

	e.noteOff(0, 69)
	l, rr = wtRender(e, 44100)
	// Release is linear in dB: 100 dB per second.
	for _, sec := range []float64{0.1, 0.3, 0.6} {
		want := 0.1 * math.Pow(10, -sec*100/20)
		got := wtGain(l, rr, int(sec*wtTestRate))
		if got < want*0.9 || got > want*1.1 {
			t.Errorf("release after %.1f s: gain %.6f, want %.6f +-10%%", sec, got, want)
		}
	}
	if e.active() {
		t.Error("voice still active after the release reached -100 dB")
	}
}

func TestWavetableDelayAndKeyScaling(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r.VolumeEnvelope = DAHDSR{Delay: 0.05, Hold: 0.1, Decay: 1, Sustain: 100, Release: 0.1}
	r.KeyToVolHold = 1200 // hold doubles per key below 60.
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 60, 127) // hold 0.1 s, then the fall to silence in 1 s.
	e.noteOn(1, 59, 127) // hold 0.2 s.
	l, rr := wtRender(e, 22050)
	if wtGain(l, rr, int(0.04*wtTestRate)) != 0 {
		t.Error("sound during the delay")
	}
	// Key 60 at t=0.35 s: 0.2 s into the decay: 20 dB down. Key 59: 0.1 s: 10 dB.
	want := math.Pow(10, -20.0/20) + math.Pow(10, -10.0/20)
	near(t, "two keys with scaled hold", wtGain(l, rr, int(0.35*wtTestRate)), want, 0.01)
}

func TestWavetableVelocityAndAttenuation(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r2 := r
	r2.Attenuation = 6.0206
	gainAt := func(rg Region, vel uint8) float64 {
		e := wtTestEngine(wtTestTable(wtTestPreset(rg)))
		e.noteOn(0, 69, vel)
		l, rr := wtRender(e, 2000)
		return wtGain(l, rr, 1999)
	}
	full := gainAt(r, 127)
	near(t, "full velocity", full, 1, 0.001)
	near(t, "velocity 64 (concave)", gainAt(r, 64), sq(64.0/127), 0.002)
	near(t, "velocity 32", gainAt(r, 32), sq(32.0/127), 0.002)
	near(t, "region attenuation 6 dB", gainAt(r2, 127), 0.5, 0.002)
	r.FixedVelocity = 127
	near(t, "fixed velocity", gainAt(r, 10), 1, 0.001)
}

func TestWavetableChannelVolumeAndExpression(t *testing.T) {
	e := wtTestEngine(wtTestTable(wtTestPreset(wtTestRegion(wtConstant))))
	e.setChannel(0, channelParams{volume: 64, expression: 100, pan: 64})
	e.noteOn(0, 69, 127)
	l, r := wtRender(e, 2000)
	near(t, "gain", wtGain(l, r, 1999), sq(64.0/127)*sq(100.0/127), 0.002)
	// A change on a sounding note ramps to the new level.
	e.setChannel(0, channelParams{volume: 127, expression: 127, pan: 64})
	l, r = wtRender(e, 500)
	near(t, "gain after the change", wtGain(l, r, 499), 1, 0.002)
}

// wtRenderWithin renders n frames and fails when that takes longer than a
// few seconds, which is what an endless loop in a voice looks like.
func wtRenderWithin(t *testing.T, e *wtEngine, n int) (l, r []float32) {
	t.Helper()
	l, r = make([]float32, n), make([]float32, n)
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.render(l, r)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("render did not return: the voice is stuck")
	}
	for i := range l {
		if math.IsNaN(float64(l[i])) || math.IsInf(float64(l[i]), 0) || math.IsNaN(float64(r[i])) || math.IsInf(float64(r[i]), 0) {
			t.Fatalf("frame %d is not finite: %v %v", i, l[i], r[i])
		}
	}
	return l, r
}

func TestWavetableExtremePitchRendersPromptly(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(r *Region)
		rate int // sample rate override, 0 for none.
	}{
		{"scale tuning 1200 at key 127", func(r *Region) { r.RootKey, r.ScaleTuning = 0, 1200 }, 0},
		{"huge tune", func(r *Region) { r.Tune = 1e300 }, 0},
		{"infinite tune", func(r *Region) { r.Tune = math.Inf(1) }, 0},
		{"negative infinite tune", func(r *Region) { r.Tune = math.Inf(-1) }, 0},
		{"NaN tune", func(r *Region) { r.Tune = math.NaN() }, 0},
		{"NaN scale tuning", func(r *Region) { r.ScaleTuning = math.NaN() }, 0},
		{"sample rate at the int32 limit", func(r *Region) {}, math.MaxInt32},
		{"vibrato beyond the range", func(r *Region) { r.VibLFOToPitch, r.VibratoLFO = 1e9, LFO{Frequency: 5} }, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := wtTestRegion(wtSine441)
			tc.mod(&r)
			w := wtTestTable(wtTestPreset(r))
			if tc.rate != 0 {
				w.Samples[wtSine441].RateHz = tc.rate
			}
			e := wtTestEngine(w)
			e.noteOn(0, 127, 100)
			wtRenderWithin(t, e, 4096)
		})
	}
}

func TestWavetablePitchIsClamped(t *testing.T) {
	render := func(tune float64) []float32 {
		r := wtTestRegion(wtSine441)
		r.Tune = tune
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		e.noteOn(0, 69, 100)
		l, _ := wtRenderWithin(t, e, 2048)
		return l
	}
	atLimit, beyond := render(wtMaxPitchCents), render(wtMaxPitchCents+5000)
	for i := range atLimit {
		if atLimit[i] != beyond[i] {
			t.Fatalf("frame %d differs: %v at the limit, %v beyond it", i, atLimit[i], beyond[i])
		}
	}
}

// A full-scale sample at forte (velocity 100, volume 100, expression 127),
// centered, is scaled by the master gain on top of the SF2 curves.
func TestWavetableMasterGain(t *testing.T) {
	r := wtTestRegion(wtConstant)
	e := newWavetableEngine(wtTestTable(wtTestPreset(r)), wtTestRate)
	e.noteOn(0, 69, 100)
	l, rr := wtRender(e, 2000)
	want := sq(100.0/127) * sq(100.0/127) * wtMasterGain
	near(t, "forte gain", wtGain(l, rr, 1999), want, 0.002)
	// Many voices sum, so the mix needs headroom below unity.
	if wtMasterGain >= 1 {
		t.Errorf("wtMasterGain = %v: the mix has no headroom", wtMasterGain)
	}
}

func TestWavetableConstantPowerPan(t *testing.T) {
	r := wtTestRegion(wtConstant)
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, rr := wtRender(e, 1000)
	near(t, "center left", float64(l[999]), math.Sqrt2/2, 1e-4)
	near(t, "center right", float64(rr[999]), math.Sqrt2/2, 1e-4)

	r.Pan = -1
	e = wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, rr = wtRender(e, 1000)
	near(t, "hard left, left", float64(l[999]), 1, 1e-4)
	near(t, "hard left, right", float64(rr[999]), 0, 1e-6)

	// CC 10 is added to the region pan.
	r.Pan = 0
	e = wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.setChannel(0, channelParams{volume: 127, expression: 127, pan: 127})
	e.noteOn(0, 69, 127)
	l, rr = wtRender(e, 1000)
	near(t, "cc pan right, left", float64(l[999]), 0, 1e-6)
	near(t, "cc pan right, right", float64(rr[999]), 1, 1e-4)
}

// [W] CC 10 pans over the full range, as the measured references do,
// against the literal SF2 2.04 section 8.4.6 amount. Measured R-L at
// CC 96: Apple 7.8 dB, FluidSynth 7.7, SpessaSynth 7.8 (TiMidity 9.5, TSF
// 4.8). L-R at CC 16: Apple 14.5, FluidSynth 14.0, SpessaSynth 14.0. CC 0
// is hard left and CC 127 hard right in every reference; CC 64 is centred.
func TestWavetableCCPanRange(t *testing.T) {
	render := func(cc uint8, regionPan float64) (l, r float64) {
		reg := wtTestRegion(wtConstant)
		reg.Pan = regionPan
		e := wtTestEngine(wtTestTable(wtTestPreset(reg)))
		e.setChannel(0, channelParams{volume: 127, expression: 127, pan: cc})
		e.noteOn(0, 69, 127)
		ls, rs := wtRender(e, 1000)
		return float64(ls[999]), float64(rs[999])
	}
	db := func(a, b float64) float64 { return 20 * math.Log10(a/b) }
	for _, tc := range []struct {
		cc        uint8
		rightOver float64 // R-L in dB.
		tol       float64
	}{
		{96, 7.8, 0.15},
		{16, -14.0, 0.5},
		{64, 0, 1e-6},
	} {
		l, r := render(tc.cc, 0)
		near(t, fmt.Sprintf("cc %d R-L dB", tc.cc), db(r, l), tc.rightOver, tc.tol)
	}
	l, r := render(0, 0)
	near(t, "cc 0 right", r, 0, 1e-6)
	near(t, "cc 0 left", l, 1, 1e-4)
	l, r = render(127, 0)
	near(t, "cc 127 left", l, 0, 1e-6)
	near(t, "cc 127 right", r, 1, 1e-4)
	// The region pan adds to CC 10 and the sum is clamped to the pan
	// range (our choice, regression guard).
	l, r = render(64, -1)
	near(t, "region hard left at cc 64, right", r, 0, 1e-6)
	near(t, "region hard left at cc 64, left", l, 1, 1e-4)
}

func TestWavetableFilter(t *testing.T) {
	rms := func(sample int, cutoff, q float64) float64 {
		r := wtTestRegion(sample)
		r.FilterCutoff, r.FilterQ = cutoff, q
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		e.noteOn(0, 69, 127)
		l, _ := wtRender(e, 8000)
		return wtRMS(l[4000:])
	}
	open := rms(wtSine4410, 0, 0)
	if got := rms(wtSine4410, 20000, 0); math.Abs(got-open) > 1e-6 {
		t.Errorf("a cutoff of 20 kHz changed the output: %v vs %v", got, open)
	}
	if got := rms(wtSine4410, 500, 0); got > open*0.03 {
		t.Errorf("4410 Hz through a 500 Hz lowpass: %.4f of %.4f, want under 3%%", got, open)
	}
	if got := rms(wtSine441, 5000, 0); got < rms(wtSine441, 0, 0)*0.98 {
		t.Errorf("441 Hz through a 5 kHz lowpass lost level: %.4f", got)
	}
}

// TestWavetableSF2FilterQ checks FilterResonanceSF2 against SoundFont 2.04
// 8.1.2, generator 9 (initialFilterQ), tag S: "The filter gain at DC is
// also affected by this parameter such that the gain at DC is reduced by
// half the specified gain. For example, for a value of 100, the filter
// gain at DC would be 5 dB below unity gain, and the height of the
// resonant peak would be 10 dB above the DC gain, or 5 dB above unity
// gain." The first sentence puts that height at the cutoff. For 240 cB:
// -12 dB at DC and +12 dB at the cutoff. The 441 Hz sine is a decade below
// the 4410 Hz cutoff, where a two pole lowpass is within 0.1 dB of DC.
func TestWavetableSF2FilterQ(t *testing.T) {
	gain := func(sample int, q float64) float64 {
		r := wtTestRegion(sample)
		r.FilterCutoff, r.FilterQ = 4410, q
		r.NoDefaultVelocityFilter = true
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		e.noteOn(0, 69, 127)
		l, _ := wtRender(e, 8000)
		dry := wtTestRegion(sample)
		e = wtTestEngine(wtTestTable(wtTestPreset(dry)))
		e.noteOn(0, 69, 127)
		d, _ := wtRender(e, 8000)
		return 20 * math.Log10(wtRMS(l[4000:])/wtRMS(d[4000:]))
	}
	near(t, "Q 24 dB at DC", gain(wtSine441, 24), -12, 0.15)
	near(t, "Q 24 dB at the cutoff", gain(wtSine4410, 24), 12, 0.2)
	near(t, "Q 10 dB at DC", gain(wtSine441, 10), -5, 0.15)
	near(t, "Q 10 dB at the cutoff", gain(wtSine4410, 10), 5, 0.2)
}

func TestWavetableVelocityFilter(t *testing.T) {
	r := wtTestRegion(wtSine4410)
	r.FilterCutoff = 6000
	level := func(vel uint8) float64 {
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		e.noteOn(0, 69, vel)
		l, _ := wtRender(e, 8000)
		// Divide out the velocity gain to see the filter alone.
		return wtRMS(l[4000:]) / math.Pow(float64(vel)/127, 2)
	}
	if soft, hard := level(20), level(127); soft > hard*0.7 {
		t.Errorf("soft notes are not darker: %.3f against %.3f", soft, hard)
	}
}

func TestWavetableModulationEnvelopeToFilter(t *testing.T) {
	r := wtTestRegion(wtSine4410)
	r.FilterCutoff = 500
	r.ModEnvToFilter = 4800 // two octaves... 500 Hz to 8 kHz at full level.
	r.ModulationEnvelope = DAHDSR{Attack: 0.2, Sustain: 1}
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, 22050)
	early, late := wtRMS(l[200:1200]), wtRMS(l[20000:21000])
	if late < early*8 {
		t.Errorf("the filter did not open: %.4f then %.4f", early, late)
	}
}

// An envelope sweeps an open filter down from about 20 kHz, as DLS and
// SoundFont presets that modulate the cutoff without setting it expect.
func TestWavetableModulationEnvelopeClosesOpenFilter(t *testing.T) {
	r := wtTestRegion(wtSine4410)
	r.ModEnvToFilter = -7200 // 20 kHz down to about 300 Hz at full level.
	r.ModulationEnvelope = DAHDSR{Attack: 0.2, Sustain: 1}
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, 22050)
	early, late := wtRMS(l[200:1200]), wtRMS(l[20000:21000])
	if late > early*0.1 {
		t.Errorf("the open filter did not close: %.4f then %.4f", early, late)
	}
}

func TestWavetableVibrato(t *testing.T) {
	r := wtTestRegion(wtSine441)
	r.VibratoLFO = LFO{Frequency: 5}
	r.VibLFOToPitch = 100
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, 44100)
	// At 0.05 s and 0.15 s the 5 Hz LFO is at +-100 cents.
	up := wtFrequency(l[int(0.05*wtTestRate)-600:int(0.05*wtTestRate)+600], wtTestRate)
	down := wtFrequency(l[int(0.15*wtTestRate)-600:int(0.15*wtTestRate)+600], wtTestRate)
	near(t, "vibrato up", up, 441*math.Pow(2, 100.0/1200), 8)
	near(t, "vibrato down", down, 441*math.Pow(2, -100.0/1200), 8)
}

func TestWavetableModWheelVibrato(t *testing.T) {
	r := wtTestRegion(wtSine441)
	r.VibratoLFO = LFO{Frequency: 5}
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.setChannel(0, channelParams{volume: 127, expression: 127, pan: 64, modulation: 127})
	e.noteOn(0, 69, 127)
	l, _ := wtRender(e, 22050)
	up := wtFrequency(l[int(0.05*wtTestRate)-500:int(0.05*wtTestRate)+500], wtTestRate)
	near(t, "wheel vibrato up", up, 441*math.Pow(2, 50.0/1200), 6)
}

func TestWavetableExclusiveClass(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r.ExclusiveClass = 1
	r.VolumeEnvelope.Release = 0.5
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 42, 127)
	e.noteOn(1, 42, 127) // another channel, not cut.
	wtRender(e, 1000)
	e.noteOn(0, 46, 127)
	if got := e.voiceCount(); got != 3 {
		t.Fatalf("voices = %d, want 3 (the cut one still fading)", got)
	}
	wtRender(e, 441) // 10 ms: past the 5 ms cut.
	if got := e.voiceCount(); got != 2 {
		t.Errorf("voices = %d after the cut, want 2", got)
	}
	for i := range e.voices {
		if v := &e.voices[i]; v.used && v.channel == 0 && v.key == 42 {
			t.Error("the cut voice survives")
		}
	}
}

func TestWavetableLayers(t *testing.T) {
	a, b := wtTestRegion(wtConstant), wtTestRegion(wtConstant)
	b.Attenuation = 6.0206
	high := wtTestRegion(wtConstant)
	high.KeyLo = 100
	low := wtTestRegion(wtConstant)
	low.VelHi = 50
	e := wtTestEngine(wtTestTable(wtTestPreset(a, b, high, low)))
	e.noteOn(0, 69, 100)
	if got := e.voiceCount(); got != 2 {
		t.Fatalf("voices = %d, want the two matching regions", got)
	}
	l, r := wtRender(e, 2000)
	g := sq(100.0 / 127)
	near(t, "layer sum", wtGain(l, r, 1999), g*1.5, 0.003)
	e.noteOn(0, 110, 40)
	if got := e.voiceCount(); got != 2+4 {
		t.Errorf("voices = %d after a key and velocity that match four regions", got)
	}
}

func TestWavetableFixedKey(t *testing.T) {
	r := wtTestRegion(wtSine441)
	r.FixedKey = 69
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 93, 127)
	l, _ := wtRender(e, 22050)
	near(t, "frequency", wtFrequency(l[2000:], wtTestRate), 441, 2)
}

func TestWavetableProgramLookup(t *testing.T) {
	mk := func(name string, bank uint16, program uint8) Preset {
		p := wtTestPreset(wtTestRegion(wtConstant))
		p.Name, p.Bank, p.Program = name, bank, program
		return p
	}
	e := newWavetableEngine(wtTestTable(
		mk("piano", 0, 0), mk("organ", 0, 5),
		mk("b1p3", 1, 3), mk("b1p2", 1, 2),
		mk("kit0", DrumBank, 0), mk("room", DrumBank, 8),
	), wtTestRate)
	name := func(ch uint8) string {
		if i := e.presets[ch]; i >= 0 {
			return e.wt.Presets[i].Name
		}
		return "(silence)"
	}
	for _, tc := range []struct {
		desc    string
		channel uint8
		bank    uint16
		program uint8
		want    string
	}{
		{"exact", 0, 0, 5, "organ"},
		{"exact in bank 1 by MSB", 0, 1 << 7, 3, "b1p3"},
		{"missing bank falls back to bank 0", 0, 3 << 7, 5, "organ"},
		{"missing program takes the first of the bank", 0, 1 << 7, 9, "b1p2"},
		{"missing bank and program take the first of bank 0", 0, 7 << 7, 9, "piano"},
		{"drum kit", 9, 0, 8, "room"},
		{"drum kit ignores the bank select", 9, 5 << 7, 8, "room"},
		{"missing kit falls back to kit 0", 9, 0, 3, "kit0"},
		{"CC 0 of 1 reaches bank 1, not the drum bank", 2, 1 << 7, 3, "b1p3"},
	} {
		e.programChange(tc.channel, tc.bank, tc.program)
		if got := name(tc.channel); got != tc.want {
			t.Errorf("%s: preset %s, want %s", tc.desc, got, tc.want)
		}
	}
	e.reset()
	if name(0) != "piano" || name(9) != "kit0" {
		t.Errorf("defaults after reset: %s and %s", name(0), name(9))
	}
	// Without bank 0 a missing bank and program is silent.
	e = newWavetableEngine(wtTestTable(mk("b1p3", 1, 3)), wtTestRate)
	e.programChange(0, 7<<7, 9)
	e.noteOn(0, 60, 100)
	if name(0) != "(silence)" || e.active() {
		t.Errorf("preset %s, active %v; want a silent channel", name(0), e.active())
	}
}

// [W] Bank select MSB 0 with LSB 1 keeps bank 0 and does not reach the bank
// whose SoundFont number is 1 (an MSB bank): Apple, FluidSynth, SpessaSynth
// and TiMidity play bank 0 (440 Hz, SF2 weight 5, DLS weight 4); TSF
// (weight 1) plays bank 1. MSB 1 with LSB 5 falls back to the MSB 1 bank in
// all but TSF.
func TestWavetableBankLSBStaysInMSBBank(t *testing.T) {
	mk := func(name string, bank uint16) Preset {
		p := wtTestPreset(wtTestRegion(wtConstant))
		p.Name, p.Bank = name, bank
		return p
	}
	e := newWavetableEngine(wtTestTable(mk("bank0", 0), mk("bank1", 1)), wtTestRate)
	for _, tc := range []struct {
		bank uint16
		want string
	}{
		{0<<7 | 1, "bank0"},
		{1<<7 | 5, "bank1"},
	} {
		e.programChange(0, tc.bank, 0)
		if got := e.wt.Presets[e.presets[0]].Name; got != tc.want {
			t.Errorf("MSB %d LSB %d: preset %s, want %s", tc.bank>>7, tc.bank&127, got, tc.want)
		}
	}
}

func TestWavetableDrumChannelPlaysKit(t *testing.T) {
	melodic := wtTestRegion(wtConstant)
	melodic.Attenuation = 0
	drum := wtTestRegion(wtConstant)
	drum.Attenuation = 6.0206
	pm, pd := wtTestPreset(melodic), wtTestPreset(drum)
	pd.Bank = DrumBank
	e := wtTestEngine(wtTestTable(pm, pd))
	e.noteOn(0, 60, 127)
	e.noteOn(9, 60, 127)
	l, r := wtRender(e, 2000)
	// Only channel 0 plays the melodic preset; the kit voice is half as loud.
	near(t, "melodic plus kit", wtGain(l, r, 1999), 1.5, 0.003)
}

func TestWavetableBlockSizeIndependence(t *testing.T) {
	r := wtTestRegion(wtSine441)
	r.FilterCutoff, r.FilterQ = 900, 6
	r.ModEnvToFilter, r.ModEnvToPitch = 2400, 300
	r.ModulationEnvelope = DAHDSR{Attack: 0.05, Decay: 0.4, Sustain: 0.3, Release: 0.2}
	r.ModulationLFO = LFO{Delay: 0.01, Frequency: 3}
	r.ModLFOToPitch, r.ModLFOToFilter, r.ModLFOToVolume = 40, 600, 3
	r.VibratoLFO, r.VibLFOToPitch = LFO{Frequency: 6}, 25
	r.VolumeEnvelope = DAHDSR{Attack: 0.02, Hold: 0.05, Decay: 0.3, Sustain: 12, Release: 0.3}
	r.Pan = 0.3
	w := wtTestTable(wtTestPreset(r))

	run := func(block int) ([]float32, []float32) {
		e := wtTestEngine(w)
		var left, right []float32
		play := func(frames int) {
			for frames > 0 {
				n := min(block, frames)
				l, rr := wtRender(e, n)
				left, right = append(left, l...), append(right, rr...)
				frames -= n
			}
		}
		e.noteOn(0, 60, 100)
		play(300)
		e.noteOn(0, 67, 90)
		play(7700)
		e.noteOff(0, 60)
		e.setChannel(0, channelParams{volume: 90, expression: 127, pan: 20, modulation: 64, bend: 1.5})
		play(4000)
		e.noteOff(0, 67)
		play(12000)
		return left, right
	}
	wantL, wantR := run(24000)
	if wtRMS(wantL) < 0.05 {
		t.Fatal("reference output is silent")
	}
	for _, block := range []int{1, 7, 63, 64, 65, 500, 4096} {
		l, r := run(block)
		for i := range wantL {
			if l[i] != wantL[i] || r[i] != wantR[i] {
				t.Fatalf("block size %d: output differs at frame %d", block, i)
			}
		}
	}
}

func TestWavetableVoiceLimit(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r.VolumeEnvelope.Release = 1
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	for ch := uint8(0); ch < 16; ch++ {
		for key := uint8(0); key < 12; key++ {
			e.noteOn(ch, 30+key, 100)
		}
	}
	if got := e.voiceCount(); got != wtMaxVoices {
		t.Fatalf("voices = %d, want the limit %d", got, wtMaxVoices)
	}
	wtRender(e, 100)

	keyed := func(ch, key uint8) bool {
		for i := range e.voices {
			v := &e.voices[i]
			if v.used && v.keyed && v.channel == ch && v.key == key {
				return true
			}
		}
		return false
	}
	// Clear the table to a known set: channels 0 to 7, keys 30 to 45.
	e.reset()
	for ch := uint8(0); ch < 8; ch++ {
		for key := uint8(0); key < 16; key++ {
			vel := uint8(100)
			if ch == 3 && key == 7 {
				vel = 4 // the quietest voice.
			}
			e.noteOn(ch, 30+key, vel)
		}
	}
	e.noteOff(5, 33)
	wtRender(e, 200)
	e.noteOn(15, 90, 100)
	if got := e.voiceCount(); got != wtMaxVoices {
		t.Fatalf("voices = %d after stealing, want %d", got, wtMaxVoices)
	}
	if !keyed(15, 90) {
		t.Fatal("the new note has no voice")
	}
	for ch := uint8(0); ch < 8; ch++ {
		for key := uint8(0); key < 16; key++ {
			if ch == 5 && key == 3 {
				continue // released, stolen first.
			}
			if !keyed(ch, 30+key) {
				t.Errorf("channel %d key %d was stolen while a released voice existed", ch, 30+key)
			}
		}
	}
	// With nothing released, the quietest voice goes.
	e.noteOn(15, 91, 100)
	if keyed(3, 37) {
		t.Error("the quietest voice survived stealing")
	}
	if !keyed(15, 91) {
		t.Error("the second new note has no voice")
	}
}

// wtFillVoices starts 128 sustained voices on channels 0 to 7, keys 30 to 45,
// with the velocity vel gives.
func wtFillVoices(e *wtEngine, vel func(ch, key uint8) uint8) {
	for ch := uint8(0); ch < 8; ch++ {
		for key := uint8(0); key < 16; key++ {
			e.noteOn(ch, 30+key, vel(ch, key))
		}
	}
}

func TestWavetableStolenVoiceFadesOut(t *testing.T) {
	r := wtTestRegion(wtConstant)
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	wtFillVoices(e, func(ch, key uint8) uint8 { return 127 })
	wtRender(e, 1000)
	before, _ := wtRender(e, 8)
	// A silent new note (velocity 1) takes a voice from a full table.
	e.noteOn(15, 90, 1)
	if got := e.voiceCount(); got != wtMaxVoices {
		t.Fatalf("voices = %d, want %d", got, wtMaxVoices)
	}
	l, _ := wtRender(e, 400)
	one := float64(before[7]) / wtMaxVoices // one voice at full level.
	maxStep := 0.0
	prev := float64(before[7])
	for _, x := range l {
		maxStep = math.Max(maxStep, math.Abs(float64(x)-prev))
		prev = float64(x)
	}
	if maxStep > one/10 {
		t.Errorf("largest step %.4f when one voice of %.4f was stolen: the voice was cut, not faded", maxStep, one)
	}
	near(t, "level after the fade", float64(l[399]), float64(before[7])-one, one/50)
	if e.active() && wtRMS(l[300:]) == 0 {
		t.Error("active but silent")
	}
}

func TestWavetableStealingSparesVoicesInAttack(t *testing.T) {
	steady := wtTestRegion(wtConstant)
	slow := wtTestRegion(wtConstant)
	slow.VolumeEnvelope.Attack = 1
	p0, p1 := wtTestPreset(steady), wtTestPreset(slow)
	p1.Program = 1
	e := wtTestEngine(wtTestTable(p0, p1))
	e.programChange(8, 0, 1)
	for ch := uint8(0); ch < 8; ch++ {
		for key := uint8(0); key < 16; key++ {
			if ch == 7 && key == 15 {
				continue
			}
			vel := uint8(100)
			if ch == 3 && key == 7 {
				vel = 20 // quiet, but sustained.
			}
			e.noteOn(ch, 30+key, vel)
		}
	}
	e.noteOn(8, 60, 127) // in its attack: current level near 0.
	wtRender(e, 200)
	if got := e.voiceCount(); got != wtMaxVoices {
		t.Fatalf("voices = %d, want %d", got, wtMaxVoices)
	}
	held := func(ch, key uint8) bool {
		for i := range e.voices {
			v := &e.voices[i]
			if v.used && v.keyed && v.channel == ch && v.key == key {
				return true
			}
		}
		return false
	}
	e.noteOn(15, 90, 100)
	if !held(8, 60) {
		t.Error("the voice in its attack was stolen")
	}
	if held(3, 37) {
		t.Error("the quiet sustained voice survived")
	}
}

func TestWavetableStealingSparesTheNewNote(t *testing.T) {
	// A note of two layers, the first quiet enough to be the quietest
	// voice, must not take the voice of its own first layer.
	steady := wtTestRegion(wtConstant)
	layer := wtTestRegion(wtConstant)
	two := Preset{Name: "two", Program: 1, Regions: []Region{layer, layer}}
	e := wtTestEngine(wtTestTable(wtTestPreset(steady), two))
	e.programChange(15, 0, 1)
	for i := 0; i < wtMaxVoices-1; i++ {
		e.noteOn(uint8(i%8), uint8(i/8), 127)
	}
	wtRender(e, 200)
	e.noteOn(15, 90, 1)
	n := 0
	for i := range e.voices {
		v := &e.voices[i]
		if v.used && v.channel == 15 && v.key == 90 {
			n++
		}
	}
	if n != 2 {
		t.Errorf("the note has %d voices, want both layers", n)
	}
}

func TestWavetableStealingDoesNotAllocate(t *testing.T) {
	e := wtTestEngine(wtTestTable(wtTestPreset(wtTestRegion(wtConstant))))
	wtFillVoices(e, func(ch, key uint8) uint8 { return 100 })
	l, r := make([]float32, 256), make([]float32, 256)
	key := uint8(0)
	if n := testing.AllocsPerRun(50, func() {
		e.noteOn(15, key%100, 100)
		key++
		e.render(l, r)
	}); n != 0 {
		t.Errorf("%v allocations per stolen note and render", n)
	}
}

func TestWavetableSoundOffAndReset(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r.VolumeEnvelope.Release = 5
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 60, 100)
	e.noteOn(1, 60, 100)
	e.soundOff(0)
	wtRender(e, 441)
	if got := e.voiceCount(); got != 1 {
		t.Errorf("voices = %d after soundOff of one channel, want 1", got)
	}
	e.reset()
	if e.active() {
		t.Error("active after reset")
	}
	l, _ := wtRender(e, 64)
	if wtRMS(l) != 0 {
		t.Error("sound after reset")
	}
}

func TestWavetableRetriggerKeepsOldVoiceReleasing(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r.VolumeEnvelope.Release = 1
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 60, 127)
	wtRender(e, 1000)
	e.noteOn(0, 60, 127)
	if got := e.voiceCount(); got != 2 {
		t.Fatalf("voices = %d, want old and new", got)
	}
	e.noteOff(0, 60)
	l, rr := wtRender(e, 22050)
	if g := wtGain(l, rr, 0); g < 0.9 {
		t.Errorf("the old voice cut the sound: %.3f", g)
	}
	if got := e.voiceCount(); got != 2 {
		t.Errorf("voices = %d, want both still releasing", got)
	}
}

// TestWavetableRestrikeUnderPedalKeepsOldVoice checks that a key struck
// again while a pedal holds its note leaves the old voice in its sustain
// until pedalOff, which releases it and keeps the new voice keyed (evidence
// W: FluidSynth, SpessaSynth, TSF and Apple renders of a re-struck
// sustained note keep both voices).
func TestWavetableRestrikeUnderPedalKeepsOldVoice(t *testing.T) {
	keyed := func(e *wtEngine) (old, cur bool) {
		for i := range e.voices {
			if v := &e.voices[i]; v.used && v.up {
				old = v.keyed
			} else if v.used {
				cur = v.keyed
			}
		}
		return old, cur
	}
	r := wtTestRegion(wtConstant)
	r.VolumeEnvelope.Release = 1
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 60, 127)
	wtRender(e, 1000)
	e.keyUp(0, 60)
	e.noteOn(0, 60, 127)
	if got := e.voiceCount(); got != 2 {
		t.Fatalf("voices = %d, want old and new", got)
	}
	if old, cur := keyed(e); !old || !cur {
		t.Fatalf("keyed after re-strike: old %v, new %v; want both", old, cur)
	}
	e.pedalOff(0, 60)
	if old, cur := keyed(e); old || !cur {
		t.Fatalf("keyed after pedal off: old %v, new %v; want the new one only", old, cur)
	}
}

func TestWavetableThroughSynth(t *testing.T) {
	// A Wavetable is a Bank: a note through NewRenderer sounds.
	var b Bank = wtTestTable(wtTestPreset(wtTestRegion(wtSine441)))
	e := b.newEngine(wtTestRate)
	e.noteOn(0, 69, 100)
	l, r := make([]float32, 4096), make([]float32, 4096)
	e.render(l, r)
	if wtRMS(l[2000:]) < 0.01 {
		t.Error("silent")
	}
}

func BenchmarkWavetableRender(b *testing.B) {
	r := wtTestRegion(wtSine441)
	r.FilterCutoff, r.FilterQ = 3000, 3
	r.ModEnvToFilter = 1200
	r.ModulationEnvelope = DAHDSR{Attack: 0.1, Sustain: 0.5}
	r.VibratoLFO, r.VibLFOToPitch = LFO{Frequency: 5}, 20
	r.VolumeEnvelope = DAHDSR{Attack: 0.01, Sustain: 3, Release: 0.3}
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	for i := 0; i < 32; i++ {
		e.noteOn(uint8(i%16), uint8(40+i), 100)
	}
	const block = 512
	l, rr := make([]float32, block), make([]float32, block)
	e.render(l, rr)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.render(l, rr)
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*block), "ns/frame")
}

// TestWavetableResetPolyPressure checks the engine side of the RP-015 item
// that resets the poly pressure of all notes to 0 (evidence S): held and
// releasing voices of the channel drop to 0, another channel keeps its
// pressure.
func TestWavetableResetPolyPressure(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r.VolumeEnvelope.Release = 1
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 60, 100)
	e.noteOn(0, 62, 100)
	e.noteOn(1, 60, 100)
	for _, n := range [][2]uint8{{0, 60}, {0, 62}, {1, 60}} {
		e.polyPressure(n[0], n[1], 90)
	}
	e.noteOff(0, 62) // releasing, still a note.
	e.resetPolyPressure(0)
	for i := range e.voices {
		v := &e.voices[i]
		if !v.used {
			continue
		}
		want := uint8(0)
		if v.channel == 1 {
			want = 90
		}
		if v.pressure != want {
			t.Errorf("channel %d key %d (keyed %v): pressure %d, want %d", v.channel, v.key, v.keyed, v.pressure, want)
		}
	}
}
