package synth

import (
	"math"
	"slices"
	"testing"
)

// wtDryScene renders a fixed scene of three notes with a release, panned
// and filtered, and returns an FNV hash of the output bits.
func wtDryScene(setup func(e *wtEngine)) []float32 {
	r := wtTestRegion(wtSine441)
	r.FilterCutoff, r.FilterQ = 2000, 3
	r.VolumeEnvelope = DAHDSR{Attack: 0.01, Sustain: 6, Decay: 1, Release: 0.2}
	r.Pan = 0.25
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	if setup != nil {
		setup(e)
	}
	e.noteOn(0, 60, 100)
	e.noteOn(0, 64, 90)
	e.noteOn(1, 67, 80)
	var out []float32
	for step := 0; step < 4; step++ {
		l, rr := wtRender(e, 4410)
		for i := range l {
			out = append(out, l[i], rr[i])
		}
		if step == 1 {
			e.noteOff(0, 60)
			e.noteOff(0, 64)
		}
	}
	return out
}

func TestWavetableDryOutputUnchanged(t *testing.T) {
	// A dry scene (no sends) must render as before the effects existed, or
	// existing mixes change.
	// Golden values from our own output, a regression guard only.
	checkRMS(t, wtDryScene(nil), []float64{
		0.29995326, 0.199378746, 0.20196609, 0.189936808,
		0.115754407, 0.0913253763, 0.0906449039, 0.0904470421,
	})
}

// wtFXEngine returns an engine with one centered sine region whose channel 0
// has the given sends.
func wtFXEngine(reverb, chorus uint8) *wtEngine {
	r := wtTestRegion(wtSine441)
	r.VolumeEnvelope = DAHDSR{Release: 0.05}
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.setChannel(0, channelParams{volume: 127, expression: 127, pan: 64, reverb: reverb, chorus: chorus})
	return e
}

func wtPeak(x []float32) float64 {
	var p float64
	for _, v := range x {
		p = math.Max(p, math.Abs(float64(v)))
	}
	return p
}

func TestWavetableSendsFromRegionAndController(t *testing.T) {
	cases := []struct {
		name                    string
		regionRev, regionChorus float64
		reverb, chor            uint8
		wantR, wantC            float64
	}{
		{"no sends", 0, 0, 0, 0, 0, 0},
		{"controller only", 0, 0, 127, 127, 0.2, 0.2},
		{"GM default reverb", 0, 0, 40, 0, 0.2 * 40 / 127, 0},
		{"region adds to controller", 0.5, 0.25, 127, 127, 0.7, 0.45},
		{"clamped to one", 0.9, 1, 127, 127, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &Region{ReverbSend: tc.regionRev, ChorusSend: tc.regionChorus}
			gr, gc := wtSends(r, &channelParams{reverb: tc.reverb, chorus: tc.chor}, 0, 0)
			near(t, "reverb send", gr, tc.wantR, 1e-12)
			near(t, "chorus send", gc, tc.wantC, 1e-12)
		})
	}
}

func TestWavetableReverbTailOutlivesVoiceAndDecays(t *testing.T) {
	// Without a tail a note ends abruptly: the reverb is what a listener
	// hears after the key is up.
	e := wtFXEngine(127, 0)
	e.noteOn(0, 69, 127)
	wtRender(e, wtTestRate/5)
	e.noteOff(0, 69)
	wtRender(e, wtTestRate/10) // the 50 ms release is over.
	if e.voiceCount() != 0 {
		t.Fatalf("voice still in use after its release")
	}
	if !e.active() {
		t.Error("active() = false while the reverb tail rings")
	}
	l, r := wtRender(e, wtTestRate/2)
	if rms := wtRMS(l); rms < 1e-4 {
		t.Errorf("no reverb tail after the voice ended: left RMS %g", rms)
	}
	if wtRMS(l) == wtRMS(r) {
		t.Error("left and right tails are identical; the reverb should be stereo")
	}
	// The tail dies out within a bounded time and the effect then stops.
	silent := -1
	for sec := 1; sec <= 20; sec++ {
		l, r = wtRender(e, wtTestRate)
		if wtPeak(l) < 1e-6 && wtPeak(r) < 1e-6 {
			silent = sec
			break
		}
	}
	if silent < 0 {
		t.Fatal("the reverb tail did not decay within 20 s")
	}
	wtRender(e, 2*wtTestRate) // the quiet period that switches the effect off.
	if e.active() {
		t.Error("active() = true long after the tail died out")
	}
	l, r = wtRender(e, 1000)
	if wtPeak(l) != 0 || wtPeak(r) != 0 {
		t.Error("output is not exactly silent after the effect stopped")
	}
}

func TestWavetableDrySendsLeaveEffectsOff(t *testing.T) {
	// Sends of zero must not cost anything: the effects never start.
	e := wtFXEngine(0, 0)
	e.noteOn(0, 69, 127)
	wtRender(e, 4410)
	if e.fx.on {
		t.Error("effects running with all sends at zero")
	}
}

func TestWavetableChorusIsStereo(t *testing.T) {
	// A centered voice is identical in both channels when dry. The chorus
	// taps of the two sides sweep differently, which widens it.
	for _, tc := range []struct {
		name       string
		chorus     uint8
		wantWiden  bool
		reverbSend uint8
	}{
		{"chorus off", 0, false, 0},
		{"chorus on", 127, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := wtFXEngine(tc.reverbSend, tc.chorus)
			e.noteOn(0, 69, 127)
			l, r := wtRender(e, wtTestRate)
			var diff float64
			for i := 4410; i < len(l); i++ {
				diff = math.Max(diff, math.Abs(float64(l[i]-r[i])))
			}
			if tc.wantWiden && diff < 0.01 {
				t.Errorf("left and right differ by at most %g; the chorus should decorrelate them", diff)
			}
			if !tc.wantWiden && diff != 0 {
				t.Errorf("dry centered voice differs between channels by %g", diff)
			}
		})
	}
}

func TestWavetableEffectsDoNotAllocate(t *testing.T) {
	e := wtFXEngine(127, 127)
	for k := uint8(50); k < 70; k += 4 {
		e.noteOn(0, k, 100)
	}
	l, r := make([]float32, 513), make([]float32, 513)
	e.render(l, r)
	if n := testing.AllocsPerRun(50, func() { e.render(l, r) }); n != 0 {
		t.Errorf("render allocates %v times per call with effects active", n)
	}
}

func TestWavetableEffectsBlockSizeIndependence(t *testing.T) {
	// The tail must not depend on how the host splits render calls.
	run := func(block int) []float32 {
		e := wtFXEngine(100, 100)
		var out []float32
		play := func(frames int) {
			for frames > 0 {
				n := min(block, frames)
				l, _ := wtRender(e, n)
				out = append(out, l...)
				frames -= n
			}
		}
		e.noteOn(0, 69, 127)
		play(8000)
		e.noteOff(0, 69)
		play(3 * wtTestRate)
		return out
	}
	want := run(24000)
	if wtRMS(want[len(want)-wtTestRate:]) == 0 {
		t.Fatal("reference has no tail")
	}
	for _, block := range []int{1, 63, 65, 512} {
		got := run(block)
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("block size %d: output differs at frame %d", block, i)
			}
		}
	}
}

func TestChannelEffectSendControllers(t *testing.T) {
	s, e := newRecSynth(t)
	if p := e.params[1]; p.reverb != 40 || p.chorus != 0 {
		t.Fatalf("defaults reverb %d chorus %d, want 40 and 0", p.reverb, p.chorus)
	}
	run(s, e, cc(1, 91, 99), cc(1, 93, 77))
	if p := e.params[1]; p.reverb != 99 || p.chorus != 77 {
		t.Errorf("after CC 91 and 93: reverb %d chorus %d, want 99 and 77", p.reverb, p.chorus)
	}
	run(s, e, cc(1, 121, 0))
	if p := e.params[1]; p.reverb != 99 || p.chorus != 77 {
		t.Errorf("reset all controllers changed the sends to %d and %d", p.reverb, p.chorus)
	}
	var frame int64
	for _, sx := range []struct {
		name string
		data []byte
	}{{"GM", sxGMOn}, {"GS", sxGSRst}, {"XG", sxXGOn}} {
		run(s, e, cc(1, 91, 99), cc(1, 93, 77))
		if err := s.ScheduleSysEx(frame, sx.data); err != nil {
			t.Fatal(err)
		}
		readFrames(t, s, 1)
		frame++
		if p := e.params[1]; p.reverb != 40 || p.chorus != 0 {
			t.Errorf("%s reset: reverb %d chorus %d, want 40 and 0", sx.name, p.reverb, p.chorus)
		}
	}
}

func BenchmarkWavetableRenderEffects(b *testing.B) {
	for _, tc := range []struct {
		name           string
		reverb, chorus uint8
	}{{"inactive", 0, 0}, {"reverb", 127, 0}, {"reverb+chorus", 127, 127}} {
		b.Run(tc.name, func(b *testing.B) {
			r := wtTestRegion(wtSine441)
			r.FilterCutoff, r.FilterQ = 3000, 3
			r.VolumeEnvelope = DAHDSR{Attack: 0.01, Sustain: 3, Release: 0.3}
			e := wtTestEngine(wtTestTable(wtTestPreset(r)))
			for ch := range uint8(16) {
				e.setChannel(ch, channelParams{volume: 127, expression: 127, pan: 64, reverb: tc.reverb, chorus: tc.chorus})
			}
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
		})
	}
}

// wtEffectsScene renders three notes with reverb and chorus sends, a release
// and a tail, in blocks of the given size, and returns the interleaved stereo
// output.
func wtEffectsScene(block int) []float32 {
	e := wtFXEngine(100, 100)
	e.noteOn(0, 60, 100)
	e.noteOn(0, 64, 90)
	e.noteOn(0, 67, 80)
	var out []float32
	play := func(frames int) {
		for frames > 0 {
			n := min(block, frames)
			l, rr := wtRender(e, n)
			for i := range l {
				out = append(out, l[i], rr[i])
			}
			frames -= n
		}
	}
	play(6000)
	e.noteOff(0, 60)
	e.noteOff(0, 64)
	play(wtTestRate)
	return out
}

func TestWavetableEffectsOutputUnchanged(t *testing.T) {
	// The render must not depend on the block size, and must match the
	// render from before the effects were optimized.
	out := wtEffectsScene(512)
	if !slices.Equal(wtEffectsScene(1), out) {
		t.Error("blocks of 1 frame render differently from blocks of 512")
	}
	checkRMS(t, out, []float64{
		0.43054661, 0.216702499, 0.195434036, 0.194712082,
		0.202756747, 0.20363953, 0.213309941, 0.198095761,
	})
}

// BenchmarkWavetableEffectsOnly runs the reverb and the chorus alone on a
// filled bus, without any voices, in blocks of one control period.
func BenchmarkWavetableEffectsOnly(b *testing.B) {
	for _, name := range []string{"reverb", "chorus", "run"} {
		b.Run(name, func(b *testing.B) {
			f := newWTEffects(wtTestRate)
			var l, r [wtControl]float32
			for i := range f.revBus {
				x := float32(math.Sin(float64(i) * 0.3))
				f.revBus[i], f.choBus[i] = x, x
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				switch name {
				case "reverb":
					f.reverb.process(f.revBus[:], l[:], r[:])
				case "chorus":
					f.chorus.process(f.choBus[:], l[:], r[:])
				default:
					f.run(l[:], r[:], true)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*wtControl), "ns/frame")
		})
	}
}
