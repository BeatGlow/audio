package synth

import (
	"math"
	"testing"
)

// wtRampTable has a ramp sample at index 3: frame i holds i/4000.
func wtRampTable(r Region) *Wavetable {
	w := wtTestTable(wtTestPreset(r))
	d := make([]float32, 4000)
	for i := range d {
		d[i] = float32(i) / 4000
	}
	w.Samples = append(w.Samples, SampleData{Name: "ramp", Data: d, RateHz: wtTestRate})
	return w
}

// wtNoteGains plays n notes one after the other and returns the gain of
// each, measured late in the held note.
func wtNoteGains(e *wtEngine, n int) []float64 {
	var out []float64
	for range n {
		e.noteOn(0, 69, 127)
		l, r := wtRender(e, 400)
		out = append(out, wtGain(l, r, 399))
		e.noteOff(0, 69)
		wtRender(e, 4000)
	}
	return out
}

func TestWavetableRegionDelay(t *testing.T) {
	for _, tc := range []struct {
		name          string
		delay, random float64
		lo, hi        float64 // sound starts within [lo, hi] seconds.
	}{
		{"fixed", 0.05, 0, 0.05, 0.05},
		{"random", 0.02, 0.04, 0.02, 0.06},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := wtTestRegion(wtConstant)
			r.Delay = tc.delay
			r.DelayRandom = RandomRange{Hi: tc.random}
			e := wtTestEngine(wtTestTable(wtTestPreset(r)))
			e.noteOn(0, 69, 127)
			if !e.active() {
				t.Error("engine inactive while a note is delayed")
			}
			l, rr := wtRender(e, int(0.1*wtTestRate))
			first := -1
			for i := range l {
				if wtGain(l, rr, i) > 0.1 {
					first = i
					break
				}
			}
			if first < 0 {
				t.Fatal("the delayed note never sounds")
			}
			at := float64(first) / wtTestRate
			if at < tc.lo-0.002 || at > tc.hi+0.002 {
				t.Errorf("sound starts at %.4f s, want %.3f to %.3f", at, tc.lo, tc.hi)
			}
			for i := 0; i < int(tc.lo*wtTestRate)-2; i++ {
				if wtGain(l, rr, i) != 0 {
					t.Fatalf("sound at frame %d before the delay", i)
				}
			}
		})
	}
}

func TestWavetableDelayEnvelopeStartsAfterDelay(t *testing.T) {
	r := wtTestRegion(wtConstant)
	r.Delay = 0.05
	r.VolumeEnvelope = DAHDSR{Attack: 0.1, Release: 0.05}
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	e.noteOn(0, 69, 127)
	l, rr := wtRender(e, int(0.1*wtTestRate))
	// 0.025 s into a 0.1 s attack, 0.075 s after note on: a quarter.
	near(t, "gain in the attack", wtGain(l, rr, 3308), 0.25, 0.03)
}

// TestWavetableNoteOffDuringDelay checks the sfzformat.com delay page (tag
// S): "If the region receives a note-off message before delay time, the
// region won't play", but "In ARIA, if loop_mode is set to one_shot, the
// region will play regardless".
func TestWavetableNoteOffDuringDelay(t *testing.T) {
	for _, oneShot := range []bool{false, true} {
		r := wtTestRegion(wtConstant)
		r.Delay, r.OneShot = 0.05, oneShot
		e := wtTestEngine(wtTestTable(wtTestPreset(r)))
		e.noteOn(0, 69, 127)
		wtRender(e, 100)
		e.noteOff(0, 69)
		l, _ := wtRender(e, int(0.1*wtTestRate))
		if played := wtRMS(l) > 0.01; played != oneShot {
			t.Errorf("one shot %v: played %v, want %v", oneShot, played, oneShot)
		}
	}
}

func TestWavetableZeroRangesDrawNothing(t *testing.T) {
	e := wtTestEngine(wtTestTable(wtTestPreset(wtTestRegion(wtConstant))))
	wtNoteGains(e, 3)
	if e.rng != wtRandSeed {
		t.Error("a region without ranges advanced the random sequence")
	}
}

func TestWavetableGainRandom(t *testing.T) {
	r := wtTestRegion(wtConstant)
	base := wtNoteGains(wtTestEngine(wtTestTable(wtTestPreset(r))), 1)[0]
	r.GainRandom = RandomRange{Lo: -6, Hi: 3}
	gains := wtNoteGains(wtTestEngine(wtTestTable(wtTestPreset(r))), 30)
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, g := range gains {
		db := 20 * math.Log10(g/base)
		if db < -6.05 || db > 3.05 {
			t.Fatalf("gain %.2f dB outside -6 to 3", db)
		}
		lo, hi = math.Min(lo, db), math.Max(hi, db)
	}
	if hi-lo < 3 {
		t.Errorf("gains span only %.2f dB over 30 notes", hi-lo)
	}
	again := wtNoteGains(wtTestEngine(wtTestTable(wtTestPreset(r))), 30)
	for i := range gains {
		if gains[i] != again[i] {
			t.Fatalf("note %d differs between two engines: %v %v", i, gains[i], again[i])
		}
	}
}

func TestWavetablePitchRandom(t *testing.T) {
	r := wtTestRegion(wtSine441)
	r.PitchRandom = RandomRange{Hi: 100}
	e := wtTestEngine(wtTestTable(wtTestPreset(r)))
	max := 441 * math.Pow(2, 100.0/1200)
	seen := map[int]bool{}
	for range 12 {
		e.noteOn(0, 69, 127)
		l, _ := wtRender(e, 8000)
		f := wtFrequency(l[2000:], wtTestRate)
		if f < 441*0.995 || f > max*1.005 {
			t.Fatalf("frequency %.1f outside 441 to %.1f", f, max)
		}
		seen[int(f)] = true
		e.noteOff(0, 69)
		wtRender(e, 4000)
	}
	if len(seen) < 3 {
		t.Errorf("only %d distinct pitches over 12 notes", len(seen))
	}
}

func TestWavetableStartRandom(t *testing.T) {
	r := wtTestRegion(3)
	r.Loop = RegionLoopNone
	r.Start = 400
	r.StartRandom = RandomRange{Lo: 0, Hi: 1000}
	e := wtTestEngine(wtRampTable(r))
	seen := map[int]bool{}
	for range 12 {
		e.noteOn(0, 69, 127)
		l, rr := wtRender(e, 4)
		frame := wtGain(l, rr, 0) * 4000
		if frame < 399 || frame > 1401 {
			t.Fatalf("start frame %.1f outside 400 to 1400", frame)
		}
		seen[int(frame/50)] = true
		e.noteOff(0, 69)
		wtRender(e, 4000)
	}
	if len(seen) < 3 {
		t.Errorf("only %d distinct starts over 12 notes", len(seen))
	}
}
