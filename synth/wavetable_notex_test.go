package synth

import (
	"math"
	"testing"
)

// notePitch plays key on channel 0, measures its frequency over the first
// 2000 frames (at most 800 apart from the slide tests, which pass their own
// window), releases it and lets it die out.
func notePitch(e *wtEngine, key uint8) float64 {
	e.noteOn(0, key, 100)
	l, _ := wtRender(e, 2000)
	f := wtFrequency(l[100:1100], wtTestRate)
	e.noteOff(0, key)
	wtRender(e, 8192)
	return f
}

// cents is the pitch of f above the root of the test sample (441 Hz).
func cents(f float64) float64 { return 1200 * math.Log2(f/441) }

func TestNoteConstantRandom(t *testing.T) {
	for _, tc := range []struct {
		name     string
		src      ModSource
		lo, hi   float64 // the range of the cents the source can give.
		wantBoth bool    // both halves of the range are reached.
	}{
		{"unipolar", ModSourceRandom, 0, 1200, true},
		{"bipolar", ModSourceRandomBipolar, -1200, 1200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			play := func() []float64 {
				r := modRegion(wtSine441, Modulator{Source: ModInput{Source: tc.src}, Dest: ModDestPitch, Amount: 1200})
				e := wtTestEngine(modTable(r))
				var out []float64
				for range 24 {
					out = append(out, cents(notePitch(e, 69)))
				}
				return out
			}
			a, b := play(), play()
			mid := (tc.lo + tc.hi) / 2
			var below, above bool
			for i, c := range a {
				if c < tc.lo-15 || c > tc.hi+15 {
					t.Errorf("note %d is %.0f cents, outside %v to %v", i, c, tc.lo, tc.hi)
				}
				below, above = below || c < mid, above || c > mid
				if math.Abs(c-b[i]) > 1e-6 {
					t.Errorf("note %d differs between two engines: %.2f and %.2f cents", i, c, b[i])
				}
			}
			if !below || !above {
				t.Errorf("24 notes stayed on one side of %.0f cents: %.0f", mid, a)
			}
			if a[0] == a[1] && a[1] == a[2] {
				t.Errorf("notes repeat the same value: %.0f", a[:3])
			}
		})
	}
}

func TestNoteConstantRandomIsPerVoice(t *testing.T) {
	// Two modulators on one voice read the same draw: their pitch effects
	// cancel exactly.
	r := modRegion(wtSine441,
		Modulator{Source: ModInput{Source: ModSourceRandom}, Dest: ModDestPitch, Amount: 1200},
		Modulator{Source: ModInput{Source: ModSourceRandom}, Dest: ModDestPitch, Amount: -1200})
	e := wtTestEngine(modTable(r))
	for i := range 5 {
		if c := cents(notePitch(e, 69)); math.Abs(c) > 8 {
			t.Errorf("note %d is %.1f cents off, want the draws to cancel", i, c)
		}
	}
}

func TestNoteConstantAlternate(t *testing.T) {
	r := modRegion(wtSine441, Modulator{Source: ModInput{Source: ModSourceAlternate}, Dest: ModDestPitch, Amount: 1200})
	e := wtTestEngine(modTable(r))
	for _, want := range []float64{0, 1200, 0, 1200, 0} {
		near(t, "cents", cents(notePitch(e, 69)), want, 8)
	}
}

func TestNoteConstantsLeaveTheRandomSequenceAlone(t *testing.T) {
	r := modRegion(wtSine441,
		Modulator{Source: ModInput{Source: ModSourceAlternate}, Dest: ModDestPitch, Amount: 100},
		Modulator{Source: ModInput{Source: ModSourceKeyDelta}, Dest: ModDestPitch, Amount: 100})
	e := wtTestEngine(modTable(r))
	before := e.rng
	e.noteOn(0, 60, 100)
	e.noteOn(0, 64, 100)
	if e.rng != before {
		t.Error("alternate and key delta drew from the random generator")
	}
}

// slide plays key after prev on one channel, with an envelope that starts
// at 1, holds it for 20 control ticks and falls to 0 in 20 more, which modulates the pitch by
// 100 cents per semitone of source. It returns the pitch in cents above the
// natural pitch of key at the start and at the end of the slide.
func slide(src ModSource, prev, key uint8) (start, end float64) {
	env := RegionEnvelope{Sustain: -1, Points: []EnvelopeSegment{{Time: 0, Level: 1}, {Time: egTicks(20), Level: 1}, {Time: egTicks(20), Level: 0}}}
	r := egRegion(env, Modulator{
		Source:       ModInput{Source: ModSourceEnvelope, Index: 0},
		AmountSource: ModInput{Source: src},
		Dest:         ModDestPitch, Amount: 100,
	})
	r.Sample = wtSine441
	e := wtTestEngine(modTable(r))
	e.noteOn(0, prev, 100)
	wtRender(e, 100)
	e.noteOff(0, prev)
	wtRender(e, 8192)
	e.noteOn(0, key, 100)
	l, _ := wtRender(e, 6000)
	nat := 441 * math.Pow(2, float64(int(key)-69)/12)
	return cents(wtFrequency(l[:1000], wtTestRate)) - cents(nat), cents(wtFrequency(l[4000:6000], wtTestRate)) - cents(nat)
}

func TestKeyDeltaSlide(t *testing.T) {
	for _, tc := range []struct {
		name      string
		src       ModSource
		prev, key uint8
		start     float64
	}{
		{"up an octave", ModSourceKeyDelta, 60, 72, 1200},
		{"down a fifth", ModSourceKeyDelta, 72, 65, -700},
		{"absolute down a fifth", ModSourceKeyDeltaAbs, 72, 65, 700},
		{"same key", ModSourceKeyDelta, 60, 60, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end := slide(tc.src, tc.prev, tc.key)
			near1(t, "start", start, tc.start, 30)
			near1(t, "end", end, 0, 15)
		})
	}
}

func TestKeyDeltaFirstNoteIsZero(t *testing.T) {
	env := RegionEnvelope{Sustain: -1, Points: []EnvelopeSegment{{Time: 0, Level: 1}, {Time: egTicks(20), Level: 1}}}
	r := egRegion(env, Modulator{
		Source:       ModInput{Source: ModSourceEnvelope},
		AmountSource: ModInput{Source: ModSourceKeyDelta}, Dest: ModDestPitch, Amount: 100,
	})
	r.Sample = wtSine441
	e := wtTestEngine(modTable(r))
	e.noteOn(0, 80, 100)
	l, _ := wtRender(e, 1000)
	near1(t, "pitch", cents(wtFrequency(l[:1000], wtTestRate))-cents(441*math.Pow(2, 11.0/12)), 0, 15)
}

func near1(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.1f, want %.1f within %.0f", what, got, want, tol)
	}
}

func BenchmarkWavetableRenderNoteConstants(b *testing.B) {
	r := modRegion(wtSine441,
		Modulator{Source: ModInput{Source: ModSourceRandomBipolar}, Dest: ModDestPitch, Amount: 100},
		Modulator{Source: ModInput{Source: ModSourceKeyDeltaAbs}, Dest: ModDestPitch, Amount: 10},
		Modulator{Source: ModInput{Source: ModSourceAlternate}, Dest: ModDestAttenuation, Amount: 1})
	e := wtTestEngine(modTable(r))
	for k := range 32 {
		e.noteOn(0, uint8(40+k), 100)
	}
	l, rr := make([]float32, 512), make([]float32, 512)
	b.ReportAllocs()
	for b.Loop() {
		e.render(l, rr)
	}
}
