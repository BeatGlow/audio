package gus

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"runtime"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

const testRate = 48000

func load(t *testing.T, p tPatch) *Patch {
	t.Helper()
	got, err := LoadPatch(bytes.NewReader(p.bytes()))
	if err != nil {
		t.Fatalf("LoadPatch: %v", err)
	}
	return got
}

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.6g, want %.6g +-%.3g", what, got, want, tol)
	}
}

// wavetable makes a bank with the patch as program 0 of bank 0.
func wavetable(p *Patch) *synth.Wavetable {
	return &synth.Wavetable{Name: "test", Samples: p.Samples, Presets: []synth.Preset{{Regions: p.Regions}}}
}

// rendered plays messages through the synth and returns the left channel.
// A message at a frame is scheduled there.
type event struct {
	frame int64
	msg   midi.Message
}

func noteOn(ch, key uint8) midi.Message {
	return midi.Message{Status: midi.NoteOn | midi.Status(ch), Data1: key, Data2: 127}
}

func noteOff(ch, key uint8) midi.Message {
	return midi.Message{Status: midi.NoteOff | midi.Status(ch), Data1: key}
}

func render(t *testing.T, wt *synth.Wavetable, frames int, events ...event) []float32 {
	t.Helper()
	f := audio.Format{RateHz: testRate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	s, err := synth.NewRenderer[float32](f, wt)
	if err != nil {
		t.Fatal(err)
	}
	// These tests measure pitch and envelopes of the dry sample, so turn
	// the default reverb send (CC 91 = 40) off on every channel.
	for ch := range uint8(16) {
		dry := midi.Message{Status: midi.ControlChange | midi.Status(ch), Data1: 91, Data2: 0}
		if err := s.Schedule(0, dry); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range events {
		if err := s.Schedule(e.frame, e.msg); err != nil {
			t.Fatal(err)
		}
	}
	buf := audio.NewBuffer[float32](2, frames)
	if n, err := s.ReadFrames(buf); err != nil || n != frames {
		t.Fatalf("ReadFrames = %d, %v", n, err)
	}
	return buf[0]
}

// frequency measures a frequency from upward zero crossings.
func frequency(x []float32) float64 {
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
	return float64(n-1) / (last - first) * testRate
}

func peak(x []float32) float64 {
	var p float64
	for _, v := range x {
		p = math.Max(p, math.Abs(float64(v)))
	}
	return p
}

func TestHeaderAndInfo(t *testing.T) {
	w := newWave(sine16(200, 100))
	w.name = "sine"
	p := load(t, tPatch{desc: "a test patch", name: "Sine", waves: []tWave{w}})
	if p.Name != "Sine" || p.Info.Description != "a test patch" || p.Info.Version != 110 {
		t.Errorf("names: %q %+v", p.Name, p.Info)
	}
	if p.Info.Instruments != 1 || p.Info.Layers != 1 || p.Info.Waves != 1 || p.Info.DataBytes != 400 {
		t.Errorf("counts: %+v", p.Info)
	}
	if len(p.Samples) != 1 || p.Samples[0].Name != "sine" || p.Samples[0].RateHz != 44100 || len(p.Samples[0].Data) != 200 {
		t.Fatalf("samples: %+v", p.Samples)
	}
	want := synth.Region{
		KeyLo: 0, KeyHi: 127, VelHi: 127, RootKey: 69, ScaleTuning: 100,
		FixedKey: -1, FixedVelocity: -1, End: 200,
		VolumeEnvelope: synth.DAHDSR{Release: flatRelease},
	}
	want.Pan = (7 - 7.5) / 7.5
	if len(p.Regions) != 1 || !reflect.DeepEqual(p.Regions[0], want) {
		t.Errorf("region\n got %+v\nwant %+v", p.Regions, want)
	}
	old := load(t, tPatch{magic: "GF1PATCH100", waves: []tWave{w}})
	if old.Info.Version != 100 {
		t.Errorf("version %d", old.Info.Version)
	}
}

func TestSampleFormats(t *testing.T) {
	for _, tc := range []struct {
		name  string
		modes byte
		data  []byte
		want  []float32
	}{
		{"8 bit signed", 0, []byte{0, 64, 0x80, 0xff}, []float32{0, 0.5, -1, -1.0 / 128}},
		{"8 bit unsigned", modeUnsigned, []byte{0x80, 0xc0, 0, 0xff}, []float32{0, 0.5, -1, 127.0 / 128}},
		{"16 bit signed", mode16Bit, pcm16(0, 16384, -32768, -1), []float32{0, 0.5, -1, -1.0 / 32768}},
		{"16 bit unsigned", mode16Bit | modeUnsigned, pcm16(-32768, -16384, 0, -1), []float32{0, 0.5, -1, 32767.0 / 32768}},
		{"odd 16 bit size drops a byte", mode16Bit, append(pcm16(16384), 0x7f), []float32{0.5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWave(tc.data)
			w.modes = tc.modes
			p := load(t, tPatch{waves: []tWave{w}})
			got := p.Samples[0].Data
			if len(got) != len(tc.want) {
				t.Fatalf("%d frames, want %d", len(got), len(tc.want))
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("frame %d = %v, want %v", i, got[i], tc.want[i])
				}
			}
			if p.Regions[0].End != len(tc.want) {
				t.Errorf("End = %d", p.Regions[0].End)
			}
		})
	}
}

// keyHzMilli is the frequency of a key in milliHz.
func keyHzMilli(k int) uint32 { return uint32(math.Round(keyHz(k) * 1000)) }

func TestKeyRangesFromFrequencies(t *testing.T) {
	mk := func(name string, lo, hi uint32) tWave {
		w := newWave(constant16(100, 1000))
		w.name, w.low, w.high = name, lo, hi
		return w
	}
	ranges := func(p *Patch) [][3]int {
		var out [][3]int
		for _, r := range p.Regions {
			out = append(out, [3]int{int(r.KeyLo), int(r.KeyHi), r.Sample})
		}
		return out
	}
	eq := func(t *testing.T, got, want [][3]int) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("regions %v, want %v", got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("regions %v, want %v", got, want)
			}
		}
	}
	t.Run("boundaries between keys", func(t *testing.T) {
		// The second range starts a milliHz above the first ends, as in
		// real patch sets, with the boundary key in the second.
		a := mk("a", 8000, keyHzMilli(60)-3)
		b := mk("b", keyHzMilli(60)-2, keyHzMilli(72))
		c := mk("c", keyHzMilli(72)+1, 20000000)
		eq(t, ranges(load(t, tPatch{waves: []tWave{a, b, c}})), [][3]int{{0, 59, 0}, {60, 72, 1}, {73, 127, 2}})
	})
	t.Run("a gap goes to the closest range", func(t *testing.T) {
		a := mk("a", keyHzMilli(30), keyHzMilli(40))
		b := mk("b", keyHzMilli(51), keyHzMilli(60))
		// Keys 41 to 45 are closer to a, 46 to 50 to b.
		eq(t, ranges(load(t, tPatch{waves: []tWave{a, b}})), [][3]int{{0, 45, 0}, {46, 127, 1}})
	})
	t.Run("the first wave takes an overlap", func(t *testing.T) {
		a := mk("a", keyHzMilli(0), keyHzMilli(70))
		b := mk("b", keyHzMilli(60), keyHzMilli(127))
		p := load(t, tPatch{waves: []tWave{a, b}})
		eq(t, ranges(p), [][3]int{{0, 70, 0}, {71, 127, 1}})
	})
	t.Run("a hidden wave is unreachable", func(t *testing.T) {
		a := mk("a", 1, 20000000)
		b := mk("b", keyHzMilli(60), keyHzMilli(70))
		p := load(t, tPatch{waves: []tWave{a, b}})
		eq(t, ranges(p), [][3]int{{0, 127, 0}})
		if p.Info.Unreachable != 1 {
			t.Errorf("Unreachable = %d", p.Info.Unreachable)
		}
	})
	t.Run("zero limits", func(t *testing.T) {
		a := mk("a", 0, 0)
		eq(t, ranges(load(t, tPatch{waves: []tWave{a}})), [][3]int{{0, 127, 0}})
	})
	t.Run("reversed limits are swapped", func(t *testing.T) {
		a := mk("a", keyHzMilli(60), keyHzMilli(50))
		b := mk("b", 1, 1)
		b.high = keyHzMilli(49)
		eq(t, ranges(load(t, tPatch{waves: []tWave{a, b}})), [][3]int{{0, 49, 1}, {50, 127, 0}})
	})
}

func TestRootKeyAndTune(t *testing.T) {
	for _, tc := range []struct {
		name string
		hz   float64
		key  uint8
		tune float64
	}{
		{"A4", 440, 69, 0},
		{"C1", 32.7032, 24, 0},
		{"20 cents above C4", 261.6256 * math.Pow(2, 20.0/1200), 60, -20},
		{"30 cents below C4", 261.6256 * math.Pow(2, -30.0/1200), 60, 30},
		{"above the keyboard", 20000, 127, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWave(constant16(100, 1000))
			w.root = uint32(math.Round(tc.hz * 1000))
			r := load(t, tPatch{waves: []tWave{w}}).Regions[0]
			if r.RootKey != tc.key {
				t.Errorf("RootKey = %d, want %d", r.RootKey, tc.key)
			}
			if tc.name != "above the keyboard" {
				near(t, "Tune", r.Tune, tc.tune, 0.1)
			} else if r.Tune >= 0 {
				t.Errorf("Tune = %v, want negative for a root above key 127", r.Tune)
			}
		})
	}
	t.Run("zero root", func(t *testing.T) {
		w := newWave(constant16(100, 1000))
		w.root = 0
		p := load(t, tPatch{waves: []tWave{w}})
		if p.Regions[0].RootKey != 60 || p.Info.InvalidRoot != 1 {
			t.Errorf("RootKey %d, %+v", p.Regions[0].RootKey, p.Info)
		}
	})
}

func TestScaleTuning(t *testing.T) {
	w := newWave(constant16(100, 1000))
	w.root = 261630
	w.scaleFact, w.scaleFreq = 512, 69
	r := load(t, tPatch{waves: []tWave{w}}).Regions[0]
	near(t, "ScaleTuning", r.ScaleTuning, 50, 1e-9)
	// At the scale key 69 the pitch is nine semitones above the root:
	// RootKey+Tune must put key 69 there, whatever the factor.
	pitch := func(key float64) float64 { return r.Tune + (key-float64(r.RootKey))*r.ScaleTuning }
	near(t, "pitch at the scale key", pitch(69), 900, 0.05)
	near(t, "pitch an octave above", pitch(81), 900+12*50, 0.05)

	w.scaleFact = 1024
	r = load(t, tPatch{waves: []tWave{w}}).Regions[0]
	near(t, "default tune", r.Tune, 0, 0.05)
	w.scaleFact = 0
	r = load(t, tPatch{waves: []tWave{w}}).Regions[0]
	if r.ScaleTuning != 0 {
		t.Errorf("ScaleTuning = %v for factor 0", r.ScaleTuning)
	}
}

func TestPan(t *testing.T) {
	for _, tc := range []struct {
		balance byte
		want    float64
	}{{0, -1}, {7, -0.5 / 7.5}, {8, 0.5 / 7.5}, {15, 1}, {200, 1}} {
		w := newWave(constant16(100, 1000))
		w.balance = tc.balance
		near(t, "pan", load(t, tPatch{waves: []tWave{w}}).Regions[0].Pan, tc.want, 1e-9)
	}
}

func TestPitchThroughSynth(t *testing.T) {
	// A sine of 441 Hz at 44100 Hz, recorded at the root of 441 Hz.
	w := newWave(sine16(4410, 100))
	w.root = 441000
	p := load(t, tPatch{waves: []tWave{w}})
	wt := wavetable(p)
	for _, tc := range []struct {
		key  uint8
		want float64
	}{{69, 440}, {81, 880}, {57, 220}} {
		x := render(t, wt, testRate/2, event{0, noteOn(0, tc.key)})
		near(t, "frequency", frequency(x[2000:]), tc.want, 0.8)
	}
	// The sample rate sets the pitch: the same data at half the rate and
	// root frequency plays at half the frequency for the same root.
	w.rate = 22050
	w.root = 220500
	wt = wavetable(load(t, tPatch{waves: []tWave{w}}))
	x := render(t, wt, testRate/2, event{0, noteOn(0, 57)})
	near(t, "frequency at half rate", frequency(x[2000:]), 220, 0.8)
}

func TestScaleFactorThroughSynth(t *testing.T) {
	// 261.63 Hz at 26163 Hz, root C4, half scaling pivoting at A4.
	w := newWave(sine16(26163, 100))
	w.rate, w.root = 26163, 261630
	w.scaleFact, w.scaleFreq = 512, 69
	wt := wavetable(load(t, tPatch{waves: []tWave{w}}))
	for _, tc := range []struct {
		key  uint8
		want float64
	}{{69, 440}, {81, 440 * math.Sqrt2}, {57, 440 / math.Sqrt2}} {
		x := render(t, wt, testRate/2, event{0, noteOn(0, tc.key)})
		near(t, "frequency", frequency(x[2000:]), tc.want, tc.want*0.003)
	}
}

func TestKeyRangesThroughSynth(t *testing.T) {
	// Low wave is 220.5 Hz recorded at its root, high wave 882 Hz. The
	// boundary is between keys 66 and 67.
	lo := newWave(sine16(4410, 200))
	lo.root, lo.high = 220500, keyHzMilli(66)
	hi := newWave(sine16(4410, 50))
	hi.root, hi.low = 882000, keyHzMilli(66)+1000
	wt := wavetable(load(t, tPatch{waves: []tWave{lo, hi}}))
	// Key 57 is A3, and key 81 is A5; each plays from its own wave at the root.
	near(t, "low", frequency(render(t, wt, testRate/2, event{0, noteOn(0, 57)})[2000:]), 220, 0.8)
	near(t, "high", frequency(render(t, wt, testRate/2, event{0, noteOn(0, 81)})[2000:]), 880, 0.8)
}

func TestLoops(t *testing.T) {
	// A one second sine at 441 Hz with a loop over whole cycles.
	data := sine16(44100, 100)
	mk := func(modes byte) tWave {
		w := newWave(data)
		w.root = 441000
		w.modes = modes
		w.loopStart, w.loopEnd = 2*10000, 2*30000
		return w
	}
	t.Run("loop", func(t *testing.T) {
		p := load(t, tPatch{waves: []tWave{mk(mode16Bit | modeLoop)}})
		r := p.Regions[0]
		if r.Loop != synth.RegionLoopContinuous || r.LoopStart != 10000 || r.LoopEnd != 30000 {
			t.Fatalf("loop %v %d-%d", r.Loop, r.LoopStart, r.LoopEnd)
		}
		x := render(t, wavetable(p), 3*testRate, event{0, noteOn(0, 69)})
		if peak(x[2*testRate:]) < 0.05 {
			t.Error("the looped note dies away")
		}
		near(t, "looped pitch", frequency(x[testRate+5000:2*testRate]), 440, 0.8)
	})
	t.Run("no loop plays once", func(t *testing.T) {
		p := load(t, tPatch{waves: []tWave{mk(mode16Bit)}})
		if p.Regions[0].Loop != synth.RegionLoopNone {
			t.Fatal("loop without the loop bit")
		}
		x := render(t, wavetable(p), 3*testRate, event{0, noteOn(0, 69)})
		if peak(x[testRate+2000:]) > 1e-4 {
			t.Error("the sample keeps playing after its end")
		}
		if peak(x[:testRate/2]) < 0.05 {
			t.Error("silent")
		}
	})
	t.Run("loop continues through the release", func(t *testing.T) {
		w := mk(mode16Bit | modeLoop | modeEnvelope | modeSustain)
		// Range 3, increment 1: a fall of about 2 dB per second.
		w.rates = [6]byte{63, 63, 63, 0xc0 | 1, 63, 63}
		p := load(t, tPatch{waves: []tWave{w}})
		if p.Regions[0].Loop != synth.RegionLoopContinuous {
			t.Fatalf("Loop = %v", p.Regions[0].Loop)
		}
		x := render(t, wavetable(p), 3*testRate, event{0, noteOn(0, 69)}, event{testRate, noteOff(0, 69)})
		before := peak(x[testRate/2 : testRate])
		after := peak(x[5*testRate/2:])
		if after < 0.4*before || after > before {
			t.Errorf("level %v before and %v 1.5 s into the release", before, after)
		}
		near(t, "pitch in the release", frequency(x[2*testRate:]), 440, 0.8)
	})
	t.Run("fractions round to the nearest frame", func(t *testing.T) {
		w := mk(mode16Bit | modeLoop)
		w.loopStart, w.loopEnd = 2*100, 2*200
		w.fractions = 0x8<<4 | 0x7 // end fraction 8/16, start fraction 7/16.
		r := load(t, tPatch{waves: []tWave{w}}).Regions[0]
		if r.LoopStart != 100 || r.LoopEnd != 201 {
			t.Errorf("loop %d-%d, want 100-201", r.LoopStart, r.LoopEnd)
		}
	})
	t.Run("8 bit loops count bytes as frames", func(t *testing.T) {
		w := newWave(make([]byte, 100))
		w.modes = modeLoop
		w.loopStart, w.loopEnd = 10, 90
		r := load(t, tPatch{waves: []tWave{w}}).Regions[0]
		if r.LoopStart != 10 || r.LoopEnd != 90 {
			t.Errorf("loop %d-%d", r.LoopStart, r.LoopEnd)
		}
	})
	t.Run("end past the data is cut", func(t *testing.T) {
		w := mk(mode16Bit | modeLoop)
		w.loopEnd = 2 * 90000
		r := load(t, tPatch{waves: []tWave{w}}).Regions[0]
		if r.LoopEnd != 44100 {
			t.Errorf("LoopEnd = %d", r.LoopEnd)
		}
	})
	for _, tc := range []struct {
		name       string
		start, end uint32
	}{
		{"end before start", 200, 100},
		{"empty", 100, 100},
		{"start past the data", 2 * 50000, 2 * 60000},
	} {
		t.Run("invalid: "+tc.name, func(t *testing.T) {
			w := mk(mode16Bit | modeLoop)
			w.loopStart, w.loopEnd = tc.start, tc.end
			p := load(t, tPatch{waves: []tWave{w}})
			if p.Regions[0].Loop != synth.RegionLoopNone || p.Info.InvalidLoops != 1 {
				t.Errorf("loop %v, %+v", p.Regions[0].Loop, p.Info)
			}
		})
	}
}

func TestUnsupportedModesAreReported(t *testing.T) {
	w := newWave(constant16(1000, 100))
	w.modes = mode16Bit | modeLoop | modeBidi | modeBackward | modeClampedRl
	w.loopStart, w.loopEnd = 100, 1000
	p := load(t, tPatch{waves: []tWave{w, w}})
	if p.Info.Bidirectional != 2 || p.Info.Backward != 2 || p.Info.ClampedRelease != 2 {
		t.Errorf("info %+v", p.Info)
	}
	if r := p.Regions[0]; r.Loop != synth.RegionLoopContinuous || r.LoopStart != 50 {
		t.Errorf("a bidirectional loop must play forward: %+v", r)
	}
}

func TestEnvelopeMapping(t *testing.T) {
	const (
		dB   = 20 * 0.30102999566398120 / 16 // dB per offset step.
		fast = 63 * 44100.0 / 16             // steps per second of rate 63.
		r283 = 3 * 44100.0 / (16 * 64)       // range 2, increment 3.
		r2d  = 13 * 44100.0 / (16 * 64)      // range 2, increment 13.
	)
	mk := func(modes byte, rates, offs [6]byte) synth.Region {
		w := newWave(constant16(100, 1000))
		w.modes = mode16Bit | modes
		w.rates, w.offsets = rates, offs
		return load(t, tPatch{waves: []tWave{w}}).Regions[0]
	}
	t.Run("sustaining", func(t *testing.T) {
		r := mk(modeEnvelope|modeSustain,
			[6]byte{63, 63, 0x80 | 3, 0x80 | 13, 63, 63},
			[6]byte{255, 240, 200, 100, 50, 0})
		decay := 15/fast + 40/r283
		fall := 55 * dB
		release := 100/r2d + 50/fast + 50/fast
		e := r.VolumeEnvelope
		near(t, "attack", e.Attack, 255/fast, 1e-9)
		near(t, "sustain", e.Sustain, fall, 1e-9)
		near(t, "decay", e.Decay, decay*100/fall, 1e-9)
		near(t, "release", e.Release, release*100/(200*dB), 1e-9)
		near(t, "attenuation", r.Attenuation, 0, 1e-9)
		if e.Delay != 0 || e.Hold != 0 {
			t.Errorf("delay and hold: %+v", e)
		}
	})
	t.Run("peak below full scale", func(t *testing.T) {
		r := mk(modeEnvelope|modeSustain, [6]byte{63, 63, 63, 63, 63, 63}, [6]byte{246, 246, 246, 0, 0, 0})
		near(t, "attenuation", r.Attenuation, 9*dB, 1e-9)
		near(t, "attack", r.VolumeEnvelope.Attack, 246/fast, 1e-9)
		if r.VolumeEnvelope.Sustain != 0 || r.VolumeEnvelope.Decay != 0 {
			t.Errorf("a flat sustain has no decay: %+v", r.VolumeEnvelope)
		}
		// The walk takes 1.5 ms per 100 dB, below the minimum.
		near(t, "release", r.VolumeEnvelope.Release, minRelease, 1e-9)
	})
	t.Run("overshoot", func(t *testing.T) {
		// Rises to 200, to 250, then falls to 150: the peak is 250.
		r := mk(modeEnvelope|modeSustain, [6]byte{63, 63, 63, 63, 63, 63}, [6]byte{200, 250, 150, 0, 0, 0})
		near(t, "attack", r.VolumeEnvelope.Attack, 250/fast, 1e-9)
		near(t, "sustain", r.VolumeEnvelope.Sustain, 100*dB, 1e-9)
		near(t, "attenuation", r.Attenuation, 5*dB, 1e-9)
	})
	t.Run("without sustain the six points play through", func(t *testing.T) {
		r := mk(modeEnvelope, [6]byte{63, 63, 63, 0x80 | 13, 63, 63}, [6]byte{255, 255, 255, 128, 64, 0})
		decay := 127/r2d + 64/fast + 64/fast
		near(t, "sustain", r.VolumeEnvelope.Sustain, 255*dB, 1e-9)
		near(t, "decay", r.VolumeEnvelope.Decay, decay*100/(255*dB), 1e-9)
	})
	t.Run("no envelope", func(t *testing.T) {
		r := mk(0, [6]byte{63, 63, 63, 63, 63, 63}, [6]byte{100, 100, 100, 0, 0, 0})
		if r.VolumeEnvelope != (synth.DAHDSR{Release: flatRelease}) || r.Attenuation != 0 {
			t.Errorf("region %+v", r)
		}
	})
	t.Run("increment 0 counts as 1", func(t *testing.T) {
		r := mk(modeEnvelope|modeSustain, [6]byte{0, 63, 63, 63, 63, 63}, [6]byte{255, 255, 255, 0, 0, 0})
		near(t, "attack", r.VolumeEnvelope.Attack, 255/(44100.0/16), 1e-9)
	})
}

func TestEnvelopeTimingThroughSynth(t *testing.T) {
	// A constant sample, so the output follows the volume envelope.
	level := func(x []float32, from, to int) float64 { return peak(x[from:to]) }
	mk := func(rates, offs [6]byte) *synth.Wavetable {
		w := newWave(constant16(2000, 20000))
		w.modes = mode16Bit | modeLoop | modeEnvelope | modeSustain
		w.loopStart, w.loopEnd = 2*100, 2*1900
		w.rates, w.offsets = rates, offs
		return wavetable(load(t, tPatch{waves: []tWave{w}}))
	}
	flat := render(t, mk([6]byte{63, 63, 63, 63, 63, 63}, [6]byte{255, 255, 255, 0, 0, 0}), testRate, event{0, noteOn(0, 69)})
	ref := level(flat, testRate/2, testRate)

	t.Run("attack", func(t *testing.T) {
		// Range 2, increment 63: 255 steps at 2713 steps per second, 94 ms.
		w := mk([6]byte{0x80 | 63, 63, 63, 63, 63, 63}, [6]byte{255, 255, 255, 0, 0, 0})
		x := render(t, w, testRate, event{0, noteOn(0, 69)})
		attack := 255 / (63 * 44100.0 / (16 * 64))
		if attack < 0.09 || attack > 0.1 {
			t.Fatalf("test attack %v", attack)
		}
		half := int(attack / 2 * testRate)
		near(t, "level at half the attack", level(x, half-20, half), ref/2, ref*0.05)
		near(t, "level after the attack", level(x, testRate/2, testRate), ref, ref*0.01)
	})
	t.Run("decay to the sustain level", func(t *testing.T) {
		// Falls from 255 to 195, 22.6 dB, quickly, and holds.
		w := mk([6]byte{63, 63, 63, 63, 63, 63}, [6]byte{255, 225, 195, 0, 0, 0})
		x := render(t, w, testRate, event{0, noteOn(0, 69)})
		want := ref * math.Pow(10, -60*20*math.Log10(2)/16/20)
		near(t, "sustain level", level(x, testRate/2, testRate), want, want*0.03)
	})
	t.Run("release", func(t *testing.T) {
		// Release from 255 to 0 at range 1, increment 63: 4.9 steps per...
		// the release time for 100 dB is the fall time of the walk.
		rates := [6]byte{63, 63, 63, 0x40 | 20, 63, 63}
		offs := [6]byte{255, 255, 255, 0, 0, 0}
		w := mk(rates, offs)
		fall := 255 / (20 * 44100.0 / (16 * 8))
		x := render(t, w, testRate, event{0, noteOn(0, 69)}, event{testRate / 2, noteOff(0, 69)})
		// 20 dB below full scale is a fifth of the fall in dB terms.
		t20 := fall * 20 / (255 * 20 * math.Log10(2) / 16)
		at := testRate/2 + int(t20*testRate)
		near(t, "level 20 dB into the release", level(x, at-10, at+10), ref*0.1, ref*0.025)
		if level(x, testRate-200, testRate) > ref*0.001 {
			t.Errorf("not silent at the end of the release")
		}
	})
}

func TestLFOMapping(t *testing.T) {
	w := newWave(constant16(100, 1000))
	w.tremolo = [3]byte{38, 76, 255}
	w.vibrato = [3]byte{19, 38, 51}
	r := load(t, tPatch{waves: []tWave{w}}).Regions[0]
	near(t, "tremolo rate", r.ModulationLFO.Frequency, 2, 1e-9)
	near(t, "tremolo delay", r.ModulationLFO.Delay, 1, 1e-9)
	near(t, "tremolo depth", r.ModLFOToVolume, 20*math.Log10(1+255.0/256), 1e-9)
	near(t, "vibrato rate", r.VibratoLFO.Frequency, 1, 1e-9)
	near(t, "vibrato delay", r.VibratoLFO.Delay, 0.5, 1e-9)
	near(t, "vibrato depth", r.VibLFOToPitch, 20, 1e-9)

	w.tremolo = [3]byte{10, 0, 255} // no rate.
	w.vibrato = [3]byte{10, 212, 0} // no depth.
	r = load(t, tPatch{waves: []tWave{w}}).Regions[0]
	if r.ModulationLFO != (synth.LFO{}) || r.ModLFOToVolume != 0 || r.VibratoLFO != (synth.LFO{}) || r.VibLFOToPitch != 0 {
		t.Errorf("unused LFOs set: %+v", r)
	}
}

func TestOnlyTheFirstInstrumentAndLayer(t *testing.T) {
	p := tPatch{waves: []tWave{newWave(constant16(10, 1))}}
	raw := p.bytes()
	raw[82] = 3 // instruments.
	raw[headerSize+22] = 2
	got, err := LoadPatch(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.Info.Instruments != 3 || got.Info.Layers != 2 || len(got.Samples) != 1 {
		t.Errorf("info %+v", got.Info)
	}
}

func TestSkippedAndTruncatedWaves(t *testing.T) {
	empty := newWave(nil)
	p := load(t, tPatch{waves: []tWave{empty, newWave(constant16(10, 1))}})
	if p.Info.SkippedEmpty != 1 || len(p.Samples) != 1 || p.Regions[0].Sample != 0 {
		t.Errorf("info %+v samples %d", p.Info, len(p.Samples))
	}
	raw := tPatch{waves: []tWave{newWave(constant16(100, 1))}}.bytes()
	got, err := LoadPatch(bytes.NewReader(raw[:len(raw)-50]))
	if err != nil {
		t.Fatal(err)
	}
	if got.Info.Truncated != 1 || len(got.Samples[0].Data) != 75 {
		t.Errorf("truncated last wave: %+v, %d frames", got.Info, len(got.Samples[0].Data))
	}
}

func TestMalformed(t *testing.T) {
	good := tPatch{waves: []tWave{newWave(constant16(100, 1))}}
	two := tPatch{waves: []tWave{newWave(constant16(100, 1)), newWave(constant16(100, 1))}}
	rawTwo := two.bytes()
	cut := func(raw []byte, n int) []byte { return raw[:n] }
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"empty", nil},
		{"short header", cut(good.bytes(), 100)},
		{"wrong magic", tPatch{magic: "GF1PATCH120", waves: good.waves}.bytes()},
		{"not a patch", bytes.Repeat([]byte("RIFF"), 200)},
		{"wrong id", tPatch{id: "ID#000001", waves: good.waves}.bytes()},
		{"no instrument", tPatch{noInstrument: true, waves: good.waves}.bytes()},
		{"no layer", tPatch{noLayer: true, waves: good.waves}.bytes()},
		{"no waves", tPatch{}.bytes()},
		{"only empty waves", tPatch{waves: []tWave{newWave(nil)}}.bytes()},
		{"short instrument header", cut(good.bytes(), headerSize+10)},
		{"short layer header", cut(good.bytes(), headerSize+instHeaderSize+10)},
		{"short wave header", cut(good.bytes(), headerSize+instHeaderSize+layerSize+50)},
		{"missing second wave", tPatch{waveCount: 2, waves: good.waves}.bytes()},
		{"cut data of the first wave", cut(rawTwo, headerSize+instHeaderSize+layerSize+waveSize+20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadPatch(bytes.NewReader(tc.raw))
			if !errors.Is(err, ErrFormat) {
				t.Errorf("error %v, want ErrFormat", err)
			}
		})
	}
}

func TestHostileSizes(t *testing.T) {
	w := newWave(constant16(10, 1))
	raw := tPatch{waves: []tWave{w}}.bytes()
	size := headerSize + instHeaderSize + layerSize + 8
	t.Run("a huge size is refused", func(t *testing.T) {
		out := append([]byte{}, raw...)
		out[size], out[size+1], out[size+2], out[size+3] = 0xff, 0xff, 0xff, 0xff
		if _, err := LoadPatch(bytes.NewReader(out)); !errors.Is(err, ErrFormat) {
			t.Errorf("error %v", err)
		}
	})
	t.Run("a size within the limit allocates what the file holds", func(t *testing.T) {
		out := append([]byte{}, raw...)
		out[size], out[size+1], out[size+2], out[size+3] = 0, 0, 0, 0x01 // 16 MiB.
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		p, err := LoadPatch(bytes.NewReader(out))
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatal(err)
		}
		if p.Info.Truncated != 1 {
			t.Errorf("info %+v", p.Info)
		}
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
			t.Errorf("allocated %d bytes for a 20 byte file", grew)
		}
	})
	t.Run("MaxBytes", func(t *testing.T) {
		p := tPatch{waves: []tWave{newWave(constant16(600, 1)), newWave(constant16(600, 1))}}
		if _, err := LoadPatchWithOptions(bytes.NewReader(p.bytes()), LoadOptions{MaxBytes: 4000}); !errors.Is(err, ErrFormat) {
			t.Errorf("error %v, want ErrFormat for 4800 decoded bytes in 4000", err)
		}
		if _, err := LoadPatchWithOptions(bytes.NewReader(p.bytes()), LoadOptions{MaxBytes: 4800}); err != nil {
			t.Errorf("exact limit: %v", err)
		}
	})
}

func FuzzLoadPatch(f *testing.F) {
	w := newWave(sine16(300, 100))
	w.modes = mode16Bit | modeLoop | modeEnvelope | modeSustain
	w.loopStart, w.loopEnd = 100, 500
	w.vibrato, w.tremolo = [3]byte{1, 2, 3}, [3]byte{4, 5, 6}
	w.offsets = [6]byte{255, 200, 150, 100, 50, 0}
	w.rates = [6]byte{0x81, 0x42, 3, 0xc4, 5, 6}
	f.Add(tPatch{desc: "x", name: "n", waves: []tWave{w}}.bytes())
	lo, hi := newWave([]byte{1, 2, 3, 4}), newWave([]byte{5, 6})
	lo.high, hi.low, lo.modes = 100000, 100001, modeUnsigned|modeLoop|modeBidi
	lo.loopStart, lo.loopEnd = 1, 3
	f.Add(tPatch{waves: []tWave{lo, hi}}.bytes())
	f.Add(tPatch{magic: "GF1PATCH100", waves: []tWave{w}}.bytes()[:300])
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := LoadPatchWithOptions(bytes.NewReader(data), LoadOptions{MaxBytes: 1 << 20})
		if err != nil {
			if !errors.Is(err, ErrFormat) {
				t.Fatalf("error does not wrap ErrFormat: %v", err)
			}
			return
		}
		checkRegions(t, p.Regions, p.Samples)
		keys := 0
		for _, r := range p.Regions {
			keys += int(r.KeyHi) - int(r.KeyLo) + 1
		}
		if keys != 128 {
			t.Fatalf("regions cover %d keys", keys)
		}
	})
}

// checkRegions fails on a region that the engine could not play.
func checkRegions(t *testing.T, regions []synth.Region, samples []synth.SampleData) {
	t.Helper()
	for _, r := range regions {
		if r.Sample < 0 || r.Sample >= len(samples) {
			t.Fatalf("sample index %d of %d", r.Sample, len(samples))
		}
		l := len(samples[r.Sample].Data)
		if r.Start < 0 || r.Start >= r.End || r.End > l {
			t.Fatalf("playback range %d-%d of %d frames", r.Start, r.End, l)
		}
		if r.Loop != synth.RegionLoopNone && (r.LoopStart < 0 || r.LoopStart >= r.LoopEnd || r.LoopEnd > l) {
			t.Fatalf("loop %d-%d of %d frames", r.LoopStart, r.LoopEnd, l)
		}
		if r.KeyLo > r.KeyHi || r.KeyHi > 127 || r.VelLo > r.VelHi || r.VelHi > 127 {
			t.Fatalf("ranges %+v", r)
		}
		if r.ScaleTuning < 0 || r.Attenuation < 0 || r.Pan < -1 || r.Pan > 1 {
			t.Fatalf("out of range region %+v", r)
		}
		e := r.VolumeEnvelope
		if e.Attack < 0 || e.Decay < 0 || e.Release <= 0 || e.Sustain < 0 || e.Sustain > 100 {
			t.Fatalf("envelope %+v", e)
		}
		for _, v := range []float64{e.Attack, e.Decay, e.Release, r.Tune, r.Attenuation} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("non finite value in %+v", r)
			}
		}
	}
}

func TestDecodedBudgetCountsFloat32(t *testing.T) {
	// 8 bit data of 1000 bytes decodes to 4000 bytes.
	w := newWave(make([]byte, 1000))
	w.modes = 0
	raw := tPatch{waves: []tWave{w}}.bytes()
	if _, err := LoadPatchWithOptions(bytes.NewReader(raw), LoadOptions{MaxBytes: 3999}); !errors.Is(err, ErrFormat) {
		t.Errorf("error %v, want ErrFormat", err)
	}
	p, err := LoadPatchWithOptions(bytes.NewReader(raw), LoadOptions{MaxBytes: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if p.Info.DecodedBytes != 4000 || p.Info.DataBytes != 1000 {
		t.Errorf("info %+v", p.Info)
	}
}
