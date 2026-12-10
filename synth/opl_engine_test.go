package synth

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

const oplTestRate = 44100

func oplRender(e *oplEngine, frames int) (left, right []float32) {
	left, right = make([]float32, frames), make([]float32, frames)
	e.render(left, right)
	return left, right
}

func oplPeak(x []float32) float64 {
	var p float64
	for _, v := range x {
		p = math.Max(p, math.Abs(float64(v)))
	}
	return p
}

// oplPitch estimates the fundamental of x in Hz by autocorrelation: the
// shortest lag within 10 percent of the best correlation, refined with a
// parabola.
func oplPitch(x []float32, minHz, maxHz float64) float64 {
	lo, hi := int(oplTestRate/maxHz), int(oplTestRate/minHz)
	corr := make([]float64, hi+2)
	best := 0.0
	for lag := lo - 1; lag <= hi+1; lag++ {
		var sum float64
		for i := 0; i+lag < len(x); i++ {
			sum += float64(x[i]) * float64(x[i+lag])
		}
		corr[lag] = sum
		if lag >= lo && lag <= hi {
			best = math.Max(best, sum)
		}
	}
	for lag := lo; lag <= hi; lag++ {
		if corr[lag] >= 0.9*best && corr[lag] >= corr[lag-1] && corr[lag] >= corr[lag+1] {
			a, b, c := corr[lag-1], corr[lag], corr[lag+1]
			shift := 0.0
			if d := a - 2*b + c; d != 0 {
				shift = 0.5 * (a - c) / d
			}
			return oplTestRate / (float64(lag) + shift)
		}
	}
	return 0
}

// oplScene plays a chord, a two-voice patch, drums and releases with the
// default controllers and returns a digest of the output and the frames.
func oplScene(e *oplEngine) (string, [2][]float32) {
	var out [2][]float32
	step := func(frames int) {
		l, r := oplRender(e, frames)
		out[0], out[1] = append(out[0], l...), append(out[1], r...)
	}
	e.programChange(0, 0, 0)
	e.programChange(1, 0, 40)
	e.programChange(2, 0, 73)
	for i, k := range []uint8{48, 52, 55, 60} {
		e.noteOn(0, k, uint8(60+i*20))
	}
	e.noteOn(1, 64, 100)
	e.noteOn(2, 72, 90)
	e.noteOn(9, 36, 127)
	e.noteOn(9, 38, 100)
	step(5000)
	e.noteOff(0, 52)
	e.noteOff(9, 36)
	step(3000)
	e.noteOff(0, 48)
	e.noteOff(1, 64)
	e.noteOn(0, 67, 30)
	step(20000)
	h := sha256.New()
	for _, plane := range out {
		for _, v := range plane {
			_ = binary.Write(h, binary.LittleEndian, math.Float32bits(v))
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), out
}

func TestOPLDefaultControllersRenderAsBefore(t *testing.T) {
	_, out := oplScene(newOPLEngine(oplTestRate))
	for i := range out[0] {
		if out[0][i] != out[1][i] {
			t.Fatalf("frame %d: left %v differs from right %v at center pan", i, out[0][i], out[1][i])
		}
	}
	// Golden values from our own output: they guard against regressions
	// only, not against a reference. Last updated for the NTS key scale
	// rate bit (NTS 0 takes F-number bit 9).
	checkRMS(t, out[0], []float64{
		0.195418361, 0.16068364, 0.135690984, 0.111432012,
		0.103005454, 0.0932768814, 0.0829695129, 0.0732865054,
	})
}

func TestOPLExplicitDefaultsChangeNothing(t *testing.T) {
	want, _ := oplScene(newOPLEngine(oplTestRate))
	e := newOPLEngine(oplTestRate)
	for ch := range uint8(16) {
		e.setChannel(ch, defaultChannelParams)
	}
	if got, _ := oplScene(e); got != want {
		t.Fatalf("digest %s after setting the defaults, want %s", got, want)
	}
}

func TestOPLResetRestoresDefaults(t *testing.T) {
	want, _ := oplScene(newOPLEngine(oplTestRate))
	e := newOPLEngine(oplTestRate)
	for ch := range uint8(16) {
		e.setChannel(ch, channelParams{volume: 20, expression: 30, pan: 0, modulation: 100, bend: 5})
	}
	e.noteOn(0, 60, 100)
	oplRender(e, 1000)
	e.reset()
	if got, _ := oplScene(e); got != want {
		t.Fatalf("digest %s after reset, want %s", got, want)
	}
}

func oplNoteWith(p channelParams, frames int) (left, right []float32) {
	e := newOPLEngine(oplTestRate)
	e.setChannel(0, p)
	e.noteOn(0, 60, 100)
	return oplRender(e, frames)
}

func TestOPLPan(t *testing.T) {
	for _, tc := range []struct {
		pan        uint8
		leftLouder bool
		silent     int // 0 left, 1 right, -1 neither
	}{{0, true, 1}, {127, false, 0}} {
		p := defaultChannelParams
		p.pan = tc.pan
		l, r := oplNoteWith(p, 8000)
		quiet, loud := r, l
		if !tc.leftLouder {
			quiet, loud = l, r
		}
		if oplPeak(loud) < 0.01 || oplPeak(quiet) != 0 {
			t.Errorf("pan %d: loud side peak %v, other side %v, want sound on one side only", tc.pan, oplPeak(loud), oplPeak(quiet))
		}
	}
	p := defaultChannelParams
	p.pan = 32
	l, r := oplNoteWith(p, 8000)
	if oplPeak(l) <= oplPeak(r) || oplPeak(r) == 0 {
		t.Errorf("pan 32: left %v right %v, want left louder but both audible", oplPeak(l), oplPeak(r))
	}
}

func TestOPLPanAppliesToSoundingNote(t *testing.T) {
	e := newOPLEngine(oplTestRate)
	e.noteOn(0, 60, 100)
	oplRender(e, 4000)
	p := defaultChannelParams
	p.pan = 0
	e.setChannel(0, p)
	oplRender(e, oplTestRate/2) // let the DC filter and resampler settle.
	_, r := oplRender(e, 2000)
	if oplPeak(r) > 1.0/32768 {
		t.Fatalf("right peak %v after panning hard left", oplPeak(r))
	}
}

func TestOPLPanIsPerChannel(t *testing.T) {
	e := newOPLEngine(oplTestRate)
	p := defaultChannelParams
	p.pan = 0
	e.setChannel(0, p)
	e.noteOn(0, 60, 100)
	e.noteOn(1, 72, 100)
	_, r := oplRender(e, 8000)
	if oplPeak(r) < 0.01 {
		t.Fatal("the centered channel is missing from the right side")
	}
}

func TestOPLVolumeAndExpression(t *testing.T) {
	peak := func(p channelParams) float64 {
		l, _ := oplNoteWith(p, 6000)
		return oplPeak(l)
	}
	base := peak(defaultChannelParams)
	for name, set := range map[string]func(*channelParams, uint8){
		"volume":     func(p *channelParams, v uint8) { p.volume = v },
		"expression": func(p *channelParams, v uint8) { p.expression = v },
	} {
		p := defaultChannelParams
		set(&p, 0)
		if got := peak(p); got != 0 {
			t.Errorf("%s 0: peak %v, want silence", name, got)
		}
		set(&p, 50)
		quiet := peak(p)
		if quiet <= 0 || quiet >= base {
			t.Errorf("%s 50: peak %v, want between 0 and %v", name, quiet, base)
		}
	}
	p := defaultChannelParams
	p.volume = 127
	if loud := peak(p); loud <= base {
		t.Errorf("volume 127: peak %v, want above %v", loud, base)
	}
}

func TestOPLVolumeChangeAppliesToSoundingNote(t *testing.T) {
	e := newOPLEngine(oplTestRate)
	e.noteOn(0, 60, 100)
	l, _ := oplRender(e, 6000)
	before := oplPeak(l[3000:])
	p := defaultChannelParams
	p.volume = 30
	e.setChannel(0, p)
	oplRender(e, 1000)
	l, _ = oplRender(e, 3000)
	if after := oplPeak(l); after >= before*0.8 {
		t.Fatalf("peak %v after lowering the volume, was %v", after, before)
	}
	p.volume = 0
	e.setChannel(0, p)
	oplRender(e, oplTestRate/2)
	if l, r := oplRender(e, 2000); oplPeak(l) > 1.0/32768 || oplPeak(r) > 1.0/32768 {
		t.Fatal("volume 0 did not silence the sounding note")
	}
	p.volume = 100
	e.setChannel(0, p)
	oplRender(e, 1000)
	if l, _ := oplRender(e, 2000); oplPeak(l) == 0 {
		t.Fatal("the note stayed silent after the volume came back")
	}
}

// TestOPLVelocityCurve checks the attenuation of velocity against velocity
// 127 in level steps of 0.75 dB. Evidence W: Chocolate Doom (weight 3) and
// libADLMIDI (weight 1) renders give
//
//	velocity 1 2 4 8 16 24 32 48 64 80 96 112 127
//	steps    57 56 55 52 46 41 35 25 18 12 7 4 0
//
// ZMusic (weight 1) agrees within 3.5 dB. The fit is good to 1.5 steps.
func TestOPLVelocityCurve(t *testing.T) {
	e := newOPLEngine(oplTestRate)
	velocities := []uint8{1, 2, 4, 8, 16, 24, 32, 48, 64, 80, 96, 112, 127}
	steps := []int{57, 56, 55, 52, 46, 41, 35, 25, 18, 12, 7, 4, 0}
	for i, v := range velocities {
		got := e.attenuation(v, defaultChannelParams)
		if math.Abs(float64(got-steps[i])) > 1.5 {
			t.Errorf("velocity %d: %d steps, references give %d", v, got, steps[i])
		}
	}
}

// TestOPLVelocityLevels checks the output level of program 13, key 60, at
// low and middle velocities against the peak below velocity 127. Evidence W
// (vellow_p13): Chocolate Doom 42.1, 41.1, 38.9, 26.2, 13.5 dB; libADLMIDI
// 42.1, 41.3, 39.1, 26.3, 13.6; ZMusic 39.6, 37.5, 36.1, 26.7, 13.6, at
// velocity 2, 4, 8, 32 and 64. The test allows 2 dB around that span.
func TestOPLVelocityLevels(t *testing.T) {
	peak := func(velocity uint8) float64 {
		e := newOPLEngine(oplTestRate)
		e.programChange(0, 0, 13)
		e.noteOn(0, 60, velocity)
		l, _ := oplRender(e, 8000)
		return oplPeak(l)
	}
	full := peak(127)
	for _, c := range []struct {
		velocity uint8
		lo, hi   float64
	}{
		{2, 37.5, 44.1}, {4, 35.5, 43.3}, {8, 34.1, 41.1}, {32, 24.2, 28.7}, {64, 11.5, 15.6},
	} {
		db := -20 * math.Log10(peak(c.velocity)/full)
		if db < c.lo || db > c.hi {
			t.Errorf("velocity %d: %.1f dB below velocity 127, references give %.1f to %.1f", c.velocity, db, c.lo, c.hi)
		}
	}
}

func TestOPLPitchBend(t *testing.T) {
	const want = 1.122462048 // two semitones.
	hz := func(bend float64, live bool) float64 {
		e := newOPLEngine(oplTestRate)
		e.programChange(0, 0, 16)
		p := defaultChannelParams
		p.bend = bend
		if !live {
			e.setChannel(0, p)
		}
		e.noteOn(0, 69, 127)
		oplRender(e, 8000)
		if live {
			e.setChannel(0, p)
		}
		oplRender(e, 2000)
		l, _ := oplRender(e, 8000)
		return oplPitch(l, 100, 2000)
	}
	flat := hz(0, false)
	if !within(flat, 440, 0.01) {
		t.Fatalf("unbent note at %v Hz", flat)
	}
	for _, live := range []bool{false, true} {
		if ratio := hz(2, live) / flat; math.Abs(ratio-want) > 0.01 {
			t.Errorf("bend +2 (sounding %v): ratio %v, want %v", live, ratio, want)
		}
		if ratio := hz(-2, live) / flat; math.Abs(ratio-1/want) > 0.01 {
			t.Errorf("bend -2 (sounding %v): ratio %v, want %v", live, ratio, 1/want)
		}
	}
}

func within(got, want, fraction float64) bool { return math.Abs(got-want) <= want*fraction }

func TestOPLBendKeepsReleasingNoteReleasing(t *testing.T) {
	e := newOPLEngine(oplTestRate)
	e.noteOn(0, 60, 100)
	oplRender(e, 2000)
	e.noteOff(0, 60)
	p := defaultChannelParams
	p.bend = 1
	e.setChannel(0, p)
	for i := 0; i < 60 && e.active(); i++ {
		oplRender(e, 4096)
	}
	if e.active() {
		t.Fatal("a bend after note off keyed the note on again")
	}
}

func TestOPLHugeBendStaysSane(t *testing.T) {
	for _, bend := range []float64{127, -127} {
		e := newOPLEngine(oplTestRate)
		p := defaultChannelParams
		p.bend = bend
		e.setChannel(0, p)
		e.noteOn(0, 60, 100)
		l, _ := oplRender(e, 4000)
		for _, v := range l {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("bend %v produced %v", bend, v)
			}
		}
	}
}

// TestOPLDrumsFollowBend checks that a fixed-note instrument (GM key 45, a
// tom) follows the pitch bend. Evidence W: the frequency in Hz of the hit at
// bend -2, 0, +2 and +1 semitones is
//
//	Chocolate Doom (weight 3): 61.5, 68.1, 76.9, 71.8
//	libADLMIDI (weight 1):     61.5, 69.2, 77.6, 73.2
//	ZMusic (weight 1):         61.5, 68.1, 77.3, 71.8
//
// All three span 4 semitones over the wheel, so the ratios to the unbent hit
// are 0.903 to 0.903, 1.121 to 1.135 and 1.054 to 1.058.
func TestOPLDrumsFollowBend(t *testing.T) {
	hz := func(bend float64) float64 {
		e := newOPLEngine(oplTestRate)
		p := defaultChannelParams
		p.bend = bend
		e.setChannel(9, p)
		e.noteOn(9, 45, 127)
		oplRender(e, 1000)
		l, _ := oplRender(e, 8000)
		return oplPitch(l, 40, 200)
	}
	flat := hz(0)
	for _, c := range []struct{ bend, lo, hi float64 }{
		{-2, 0.88, 0.92},
		{2, 1.11, 1.145},
		{1, 1.045, 1.07},
	} {
		if ratio := hz(c.bend) / flat; ratio < c.lo || ratio > c.hi {
			t.Errorf("bend %+v: ratio %.3f, references give %.3f to %.3f", c.bend, ratio, c.lo, c.hi)
		}
	}
}

func TestOPLModulationVibrato(t *testing.T) {
	spread := func(mod uint8) float64 {
		e := newOPLEngine(oplTestRate)
		e.programChange(0, 0, 16)
		p := defaultChannelParams
		p.modulation = mod
		e.setChannel(0, p)
		e.noteOn(0, 69, 127)
		oplRender(e, 4000)
		lo, hi := math.Inf(1), 0.0
		for range 12 {
			l, _ := oplRender(e, 2205)
			f := oplPitch(l, 300, 700)
			lo, hi = math.Min(lo, f), math.Max(hi, f)
		}
		return 1200 * math.Log2(hi/lo)
	}
	if flat := spread(0); flat > 5 {
		t.Fatalf("pitch moves %.1f cents without modulation", flat)
	}
	if deep := spread(127); deep < 30 || deep > 120 {
		t.Fatalf("full modulation moves the pitch %.1f cents, want about 100 peak to peak", deep)
	}
	if half := spread(64); half >= spread(127) {
		t.Fatalf("half modulation (%.1f cents) is not shallower than full", half)
	}
}

func TestOPLVibratoIsReadSizeIndependent(t *testing.T) {
	run := func(chunk int) []float32 {
		e := newOPLEngine(oplTestRate)
		p := defaultChannelParams
		p.modulation = 127
		e.setChannel(0, p)
		e.noteOn(0, 60, 100)
		var out []float32
		for len(out) < 12000 {
			l, _ := oplRender(e, chunk)
			out = append(out, l...)
		}
		return out[:12000]
	}
	a, b := run(12000), run(100)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("frame %d differs between read sizes", i)
		}
	}
}

func TestOPLSoundOff(t *testing.T) {
	e := newOPLEngine(oplTestRate)
	e.programChange(0, 0, 0)
	e.noteOn(0, 60, 127)
	e.noteOn(0, 64, 127)
	e.noteOn(1, 72, 127)
	oplRender(e, 4000)
	e.soundOff(0)
	oplRender(e, 1500) // 34 ms to fade and flush the resampler.
	l, _ := oplRender(e, 2000)
	if p := oplPeak(l); p < 0.001 {
		t.Fatalf("channel 1 fell silent with channel 0 (peak %v)", p)
	}
	e.soundOff(1)
	oplRender(e, 1500)
	l, _ = oplRender(e, 500)
	if oplPeak(l) > 1e-3 {
		t.Fatalf("peak %v 34 ms after soundOff", oplPeak(l))
	}
	oplRender(e, oplTestRate/2)
	l, r := oplRender(e, 2000)
	if oplPeak(l) > 1.0/32768 || oplPeak(r) > 1.0/32768 {
		t.Fatalf("peaks %v %v after soundOff", oplPeak(l), oplPeak(r))
	}
	for i := 0; i < 20 && e.active(); i++ {
		oplRender(e, 512)
	}
	if e.active() {
		t.Fatal("still active after soundOff")
	}
	// The slots are reusable.
	e.noteOn(0, 60, 127)
	if l, _ := oplRender(e, 3000); oplPeak(l) == 0 {
		t.Fatal("no sound from a note after soundOff")
	}
}

func TestOPLSoundOffBeatsNoteOffRelease(t *testing.T) {
	tail := func(cut bool) float64 {
		e := newOPLEngine(oplTestRate)
		e.programChange(0, 0, 0)
		e.noteOn(0, 60, 127)
		oplRender(e, 4000)
		if cut {
			e.soundOff(0)
		} else {
			e.noteOff(0, 60)
		}
		oplRender(e, 2000)
		l, _ := oplRender(e, 2000)
		return oplPeak(l)
	}
	if soft, hard := tail(false), tail(true); hard >= soft/10 {
		t.Fatalf("tail after soundOff %v, after noteOff %v", hard, soft)
	}
}

func TestOPLPanGains(t *testing.T) {
	if l, r := oplPanGains(64); l != 1 || r != 1 {
		t.Fatalf("center gains %v %v, want 1 1", l, r)
	}
	if l, r := oplPanGains(0); l <= 1 || r != 0 {
		t.Fatalf("hard left gains %v %v", l, r)
	}
	if l, r := oplPanGains(127); l != 0 && l > 1e-6 || r <= 1 {
		t.Fatalf("hard right gains %v %v", l, r)
	}
}

// oplKeyedVoices counts the keyed voices of a key and those keyUp marked.
func oplKeyedVoices(e *oplEngine, ch, key uint8) (keyed, up int) {
	for _, v := range e.voices {
		if v.state == oplKeyed && v.midi == ch && v.key == key {
			keyed++
			if v.up {
				up++
			}
		}
	}
	return keyed, up
}

// TestOPLRestrikeUnderPedal checks that a key struck again while a pedal
// holds its note keeps the old voice keyed until pedalOff, which leaves the
// new one (evidence W: FluidSynth, SpessaSynth, TSF and Apple renders of a
// re-struck sustained note keep both).
func TestOPLRestrikeUnderPedal(t *testing.T) {
	e := newOPLEngine(oplTestRate)
	e.noteOn(0, 69, 100)
	oplRender(e, 2000)
	n, _ := oplKeyedVoices(e, 0, 69) // two for a two-voice instrument.
	e.keyUp(0, 69)
	e.noteOn(0, 69, 100)
	if k, up := oplKeyedVoices(e, 0, 69); k != 2*n || up != n {
		t.Fatalf("after re-strike: %d keyed, %d held by the pedal; want %d and %d", k, up, 2*n, n)
	}
	e.pedalOff(0, 69)
	if k, up := oplKeyedVoices(e, 0, 69); k != n || up != 0 {
		t.Fatalf("after pedal off: %d keyed, %d held by the pedal; want the %d new voices only", k, up, n)
	}
	e.noteOff(0, 69)
	if k, _ := oplKeyedVoices(e, 0, 69); k != 0 {
		t.Fatalf("after note off: %d keyed, want 0", k)
	}
}
