package synth

import (
	"math"
	"testing"
)

// wtStereoEngine plays sine441 as the left and sine4410 as the right
// channel of one stereo region.
func wtStereoEngine(mod func(*Region)) *wtEngine {
	r := wtTestRegion(wtSine441)
	r.Stereo, r.SampleRight, r.Width = true, wtSine4410, 1
	if mod != nil {
		mod(&r)
	}
	return wtTestEngine(wtTestTable(wtTestPreset(r)))
}

// wtToneDB is the level in dB of the sine of period frames in x, by
// correlation over whole periods.
func wtToneDB(x []float32, period int) float64 {
	n := len(x) / period * period
	var c, s float64
	for i, v := range x[:n] {
		ss, cc := math.Sincos(2 * math.Pi * float64(i) / float64(period))
		c += float64(v) * cc
		s += float64(v) * ss
	}
	return 10 * math.Log10((c*c+s*s)*4/float64(n*n)+1e-30)
}

// TestWavetableStereoWidth checks the channel mix of a stereo region
// against sforzando 1.982 (tag C: matches the sforzando render, which
// liquidsfz shares and sfizz does not; renders of a stereo sample with a
// 1 kHz left and a 250 Hz right channel): dB of each channel in each output
// re width=100 at the centre, with sine441 as the left and sine4410 as the
// right channel.
func TestWavetableStereoWidth(t *testing.T) {
	levels := func(mod func(*Region)) (ownL, otherL, ownR, otherR float64) {
		e := wtStereoEngine(mod)
		e.noteOn(0, 69, 127)
		wtRender(e, 500)
		l, r := wtRender(e, 8000)
		return wtToneDB(l, 100), wtToneDB(l, 10), wtToneDB(r, 10), wtToneDB(r, 100)
	}
	refL, _, refR, _ := levels(nil)
	// At width 100 each output plays its channel at the level of a centred
	// mono region (tag W: sforzando 1.982, sfizz and liquidsfz renders at
	// 0.00 dB).
	mono := wtTestEngine(wtTestTable(wtTestPreset(wtTestRegion(wtSine441))))
	mono.noteOn(0, 69, 127)
	wtRender(mono, 500)
	ml, _ := wtRender(mono, 8000)
	near(t, "width 100 left re mono centre (dB)", refL-wtToneDB(ml, 100), 0, 0.05)
	const silent = -200.0
	for _, tc := range []struct {
		name                       string
		width, pan                 float64
		ownL, otherL, ownR, otherR float64
	}{
		{"width 0 (w_0)", 0, 0, -6.02, -6.02, -6.02, -6.02},
		{"width 50 (w_50)", 0.5, 0, -2.50, -12.04, -2.50, -12.04},
		{"width 200 (w_200)", 2, 0, 3.52, -6.02, 3.52, -6.02},
		{"width -100 (w_m100)", -1, 0, silent, 0, silent, 0},
		{"pan 50 (w_pan50)", 1, 0.5, -5.33, silent, 2.32, silent},
		{"pan -100 (w_panm100)", 1, -1, 3.01, silent, silent, silent},
	} {
		ownL, otherL, ownR, otherR := levels(func(r *Region) { r.Width, r.Pan = tc.width, tc.pan })
		for _, c := range []struct {
			what      string
			got, want float64
		}{
			{"left channel in left output", ownL - refL, tc.ownL},
			{"right channel in left output", otherL - refL, tc.otherL},
			{"right channel in right output", ownR - refR, tc.ownR},
			{"left channel in right output", otherR - refR, tc.otherR},
		} {
			if c.want == silent {
				if c.got > -60 {
					t.Errorf("%s: %s %.2f dB, sforzando silent", tc.name, c.what, c.got)
				}
			} else if math.Abs(c.got-c.want) > 0.1 {
				t.Errorf("%s: %s %.2f dB, sforzando %.2f", tc.name, c.what, c.got, c.want)
			}
		}
	}
}

func TestWavetableStereoSharesNoteDraw(t *testing.T) {
	// The pitch draw is made once: both channels play the same detune, so
	// the right sample (ten times the frequency) stays exactly ten times
	// faster. Two draws would break that ratio.
	for note := range 6 {
		e := wtStereoEngine(func(r *Region) { r.PitchRandom = RandomRange{Hi: 1200} })
		for range note {
			e.noteOn(1, 60, 1) // advances the engine random state.
			e.noteOff(1, 60)
		}
		e.noteOn(0, 69, 127)
		wtRender(e, 500)
		l, r := wtRender(e, 8000)
		fl, fr := wtFrequency(l, wtTestRate), wtFrequency(r, wtTestRate)
		near(t, "frequency ratio", fr/fl, 10, 0.05)
	}
	e := wtStereoEngine(func(r *Region) { r.PitchRandom = RandomRange{Hi: 1200} })
	e.noteOn(0, 69, 127)
	wtRender(e, 500)
	l, _ := wtRender(e, 8000)
	if f := wtFrequency(l, wtTestRate); f < 450 {
		t.Errorf("left Hz = %.1f, the pitch draw had no effect", f)
	}
}

func TestWavetableStereoSharesDelay(t *testing.T) {
	e := wtStereoEngine(func(r *Region) { r.Delay, r.DelayRandom = 0.01, RandomRange{Hi: 0.02} })
	e.noteOn(0, 69, 127)
	l, r := wtRender(e, 2000)
	first := func(x []float32) int {
		for i, v := range x {
			if v != 0 {
				return i
			}
		}
		return -1
	}
	fl, fr := first(l), first(r)
	if fl < 0 || fr < 0 {
		t.Fatalf("a channel stays silent: first sound at %d and %d", fl, fr)
	}
	// The sines start at 0, so the first non-zero frame is within a frame or two of the start.
	if d := fl - fr; d < -2 || d > 2 {
		t.Errorf("channels start at frames %d and %d, want the same delay", fl, fr)
	}
}

func TestWavetableStereoReleasesTogether(t *testing.T) {
	e := wtStereoEngine(nil)
	e.noteOn(0, 69, 127)
	wtRender(e, 500)
	if n := e.voiceCount(); n != 2 {
		t.Fatalf("voices = %d, want 2", n)
	}
	e.noteOff(0, 69)
	wtRender(e, int(0.2*wtTestRate))
	if n := e.voiceCount(); n != 0 {
		t.Errorf("voices after release = %d, want 0", n)
	}
}

func TestWavetableStereoStolenAsPair(t *testing.T) {
	// The halves differ in level (at pan 50 the left channel plays mostly into
	// the quieter left output, the right one into the louder right), so the
	// quietest voices are all left halves: stealing by level alone would
	// leave right halves behind.
	e := wtStereoEngine(func(r *Region) { r.Pan, r.Width = 0.5, 0.5 })
	for i := range wtMaxVoices / 2 {
		e.noteOn(0, uint8(i), 100)
		wtRender(e, 64)
	}
	if n := e.voiceCount(); n != wtMaxVoices {
		t.Fatalf("voices = %d, want %d", n, wtMaxVoices)
	}
	// Further notes steal; the voices left must stay whole pairs.
	for i := range 5 {
		e.noteOn(0, uint8(100+i), 100)
		wtRender(e, 64)
		stamps := map[uint64]int{}
		for j := range e.voices {
			if v := &e.voices[j]; v.used {
				stamps[v.stamp]++
			}
		}
		for s, n := range stamps {
			if n != 2 {
				t.Fatalf("after note %d: stamp %d has %d voices, want pairs only", i, s, n)
			}
		}
	}
}

func TestWavetableStereoMonoUnchanged(t *testing.T) {
	// A region without Stereo ignores Width and SampleRight.
	r := wtTestRegion(wtSine441)
	r.Width, r.SampleRight = 1, wtSine4410
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	if n := e.voiceCount(); n != 1 {
		t.Fatalf("voices = %d, want 1", n)
	}
	l, rr := wtRender(e, 4000)
	for i := range l {
		if l[i] != rr[i] {
			t.Fatalf("frame %d: a mono region is off centre (%v, %v)", i, l[i], rr[i])
		}
	}
}

func TestWavetableStereoMissingRightPlaysMono(t *testing.T) {
	e := wtStereoEngine(func(r *Region) { r.SampleRight = 99 })
	e.noteOn(0, 69, 127)
	if n := e.voiceCount(); n != 1 {
		t.Errorf("voices = %d, want 1", n)
	}
	l, r := wtRender(e, 4000)
	if wtRMS(l) == 0 || wtRMS(r) == 0 || math.Abs(wtRMS(l)-wtRMS(r)) > 1e-6 {
		t.Errorf("a stereo region without a right sample should play centred, rms %v %v", wtRMS(l), wtRMS(r))
	}
}

func BenchmarkWavetableRenderStereo(b *testing.B) {
	e := wtStereoEngine(nil)
	for k := range 16 {
		e.noteOn(0, uint8(50+k), 100)
	}
	l, r := make([]float32, 512), make([]float32, 512)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.render(l, r)
	}
}
