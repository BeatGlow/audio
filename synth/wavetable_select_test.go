package synth

import (
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth/midi"
)

// wtSelRegion is a constant sample region that plays on every key with sel.
func wtSelRegion(sel Selection) Region {
	r := wtTestRegion(wtConstant)
	r.Selection = sel
	return r
}

func wtSelEngine(rs ...Region) *wtEngine { return wtTestEngine(wtTestTable(wtTestPreset(rs...))) }

// wtPlay plays a note on and returns the indexes of the regions that
// started a voice, in order.
func wtPlay(e *wtEngine, ch, key, vel uint8) []int {
	before := e.stamp
	e.noteOn(ch, key, vel)
	return wtStarted(e, ch, before)
}

func wtStarted(e *wtEngine, ch uint8, before uint64) []int {
	pi := e.presets[ch]
	regions := e.wt.Presets[pi].Regions
	var got []int
	for i := range e.voices {
		v := &e.voices[i]
		if !v.used || v.stamp <= before {
			continue
		}
		for ri := range regions {
			if v.r == &regions[ri] {
				got = append(got, ri)
			}
		}
	}
	slices.Sort(got)
	return got
}

func TestWavetableSelectRoundRobin(t *testing.T) {
	var rs []Region
	for i := 1; i <= 3; i++ {
		rs = append(rs, wtSelRegion(Selection{SeqLength: 3, SeqPosition: i}))
	}
	e := wtSelEngine(rs...)
	var got []int
	for i := 0; i < 4; i++ {
		p := wtPlay(e, 0, 60, 100)
		if len(p) != 1 {
			t.Fatalf("note %d played %v", i, p)
		}
		got = append(got, p[0])
		e.noteOff(0, 60)
	}
	if want := []int{0, 1, 2, 0}; !slices.Equal(got, want) {
		t.Errorf("round robin = %v, want %v", got, want)
	}
	// Program change and reset restart the cycle.
	e.programChange(0, 0, 0)
	if p := wtPlay(e, 0, 60, 100); !slices.Equal(p, []int{0}) {
		t.Errorf("after program change played %v, want [0]", p)
	}
	wtPlay(e, 0, 61, 100)
	e.reset()
	if p := wtPlay(e, 0, 60, 100); !slices.Equal(p, []int{0}) {
		t.Errorf("after reset played %v, want [0]", p)
	}
}

func TestWavetableSelectRoundRobinCountsOnlyMatchingNotes(t *testing.T) {
	// The counter of a region does not advance for notes outside its range.
	a := wtSelRegion(Selection{SeqLength: 2, SeqPosition: 1})
	b := wtSelRegion(Selection{SeqLength: 2, SeqPosition: 2})
	a.KeyHi, b.KeyHi = 60, 60
	e := wtSelEngine(a, b)
	if p := wtPlay(e, 0, 70, 100); len(p) != 0 {
		t.Fatalf("played %v outside the key range", p)
	}
	if p := wtPlay(e, 0, 60, 100); !slices.Equal(p, []int{0}) {
		t.Errorf("first matching note played %v, want [0]", p)
	}
}

func wtRandomRun() []int {
	e := wtSelEngine(wtSelRegion(Selection{RandLo: 0, RandHi: 0.5}), wtSelRegion(Selection{RandLo: 0.5, RandHi: 1}))
	var seq []int
	for i := 0; i < 200; i++ {
		p := wtPlay(e, 0, uint8(40+i%40), 100)
		if len(p) != 1 {
			return nil
		}
		seq = append(seq, p[0])
		e.noteOff(0, uint8(40+i%40))
	}
	return seq
}

func TestWavetableSelectRandom(t *testing.T) {
	a := wtRandomRun()
	if len(a) != 200 {
		t.Fatalf("each note must play exactly one region, got %d notes", len(a))
	}
	var n [2]int
	for _, i := range a {
		n[i]++
	}
	if n[0] < 60 || n[1] < 60 {
		t.Errorf("random split = %v, want both ranges well used", n)
	}
	if b := wtRandomRun(); !slices.Equal(a, b) {
		t.Error("two runs with the same input differ")
	}
	// reset reseeds.
	e := wtSelEngine(wtSelRegion(Selection{RandLo: 0, RandHi: 0.5}), wtSelRegion(Selection{RandLo: 0.5, RandHi: 1}))
	var first, second []int
	for round := 0; round < 2; round++ {
		e.reset()
		var seq []int
		for i := 0; i < 50; i++ {
			seq = append(seq, wtPlay(e, 0, 60, 100)...)
			e.noteOff(0, 60)
		}
		if round == 0 {
			first = seq
		} else {
			second = seq
		}
	}
	if !slices.Equal(first, second) {
		t.Error("reset did not reseed the generator")
	}
}

func TestWavetableSelectKeySwitches(t *testing.T) {
	sw := func(last, def uint8) Selection {
		return Selection{SwitchSet: true, SwitchLo: 0, SwitchHi: 10, SwitchLast: OptKey{last, true}, SwitchDefault: OptKey{def, true}}
	}
	a, b := wtSelRegion(sw(1, 1)), wtSelRegion(sw(2, 1))
	plain := wtSelRegion(Selection{})
	plain.KeyLo = 0
	e := wtSelEngine(a, b, plain)
	steps := []struct {
		key  uint8
		want []int
	}{
		{60, []int{0, 2}}, // the default articulation, before any switch.
		{2, []int{2}},     // a switch key: the plain region still plays, the switched ones do not.
		{60, []int{1, 2}},
		{1, []int{2}},
		{60, []int{0, 2}},
	}
	for i, s := range steps {
		if got := wtPlay(e, 0, s.key, 100); !slices.Equal(got, s.want) {
			t.Errorf("step %d key %d played %v, want %v", i, s.key, got, s.want)
		}
	}
	// Other channels have their own switch state.
	if got := wtPlay(e, 1, 60, 100); !slices.Equal(got, []int{0, 2}) {
		t.Errorf("channel 1 played %v, want its default [0 2]", got)
	}
	// A switch key outside every range is a normal note.
	e = wtSelEngine(a, b)
	if got := wtPlay(e, 0, 20, 100); !slices.Equal(got, []int{0}) {
		t.Errorf("played %v, want [0]", got)
	}
	// Without a default nothing plays before a switch.
	nd := Selection{SwitchSet: true, SwitchLo: 0, SwitchHi: 10, SwitchLast: OptKey{3, true}}
	e = wtSelEngine(wtSelRegion(nd))
	if got := wtPlay(e, 0, 60, 100); len(got) != 0 {
		t.Errorf("played %v before any switch without a default", got)
	}
	wtPlay(e, 0, 3, 100)
	if got := wtPlay(e, 0, 60, 100); !slices.Equal(got, []int{0}) {
		t.Errorf("played %v after the switch, want [0]", got)
	}
	// Program change restores the default.
	e = wtSelEngine(a, b)
	wtPlay(e, 0, 2, 100)
	e.programChange(0, 0, 0)
	if got := wtPlay(e, 0, 60, 100); !slices.Equal(got, []int{0}) {
		t.Errorf("after program change played %v, want [0]", got)
	}
}

func TestWavetableSelectHeldAndPreviousGates(t *testing.T) {
	type step struct {
		on  bool
		key uint8
	}
	on := func(k uint8) step { return step{true, k} }
	off := func(k uint8) step { return step{false, k} }
	tests := []struct {
		name  string
		sel   Selection
		steps []step
		final uint8
		want  bool
	}{
		{"down held", Selection{SwitchDown: OptKey{20, true}}, []step{on(20)}, 60, true},
		{"down not held", Selection{SwitchDown: OptKey{20, true}}, nil, 60, false},
		{"down released", Selection{SwitchDown: OptKey{20, true}}, []step{on(20), off(20)}, 60, false},
		{"up not held", Selection{SwitchUp: OptKey{20, true}}, nil, 60, true},
		{"up held", Selection{SwitchUp: OptKey{20, true}}, []step{on(20)}, 60, false},
		{"up released", Selection{SwitchUp: OptKey{20, true}}, []step{on(20), off(20)}, 60, true},
		{"previous match", Selection{SwitchPrevious: OptKey{50, true}}, []step{on(50), off(50)}, 60, true},
		{"previous other", Selection{SwitchPrevious: OptKey{50, true}}, []step{on(50), on(40)}, 60, false},
		{"previous none", Selection{SwitchPrevious: OptKey{50, true}}, nil, 60, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := wtSelEngine(wtSelRegion(tt.sel))
			for _, s := range tt.steps {
				if s.on {
					e.noteOn(0, s.key, 100)
				} else {
					e.noteOff(0, s.key)
				}
			}
			got := len(wtPlay(e, 0, tt.final, 100)) == 1
			if got != tt.want {
				t.Errorf("plays = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWavetableSelectFirstAndLegato(t *testing.T) {
	e := wtSelEngine(wtSelRegion(Selection{Trigger: TriggerFirst}), wtSelRegion(Selection{Trigger: TriggerLegato}))
	steps := []struct {
		on   bool
		key  uint8
		want []int
	}{
		{true, 60, []int{0}},
		{true, 64, []int{1}},
		{false, 60, nil},
		{true, 67, []int{1}}, // 64 is still held.
		{false, 64, nil},
		{false, 67, nil},
		{true, 62, []int{0}}, // everything was released.
	}
	for i, s := range steps {
		if !s.on {
			e.noteOff(0, s.key)
			continue
		}
		if got := wtPlay(e, 0, s.key, 100); !slices.Equal(got, s.want) {
			t.Errorf("step %d played %v, want %v", i, got, s.want)
		}
	}
	// Held keys are per channel, and a retriggered key is not another key.
	e = wtSelEngine(wtSelRegion(Selection{Trigger: TriggerFirst}))
	e.noteOn(0, 60, 100)
	if got := wtPlay(e, 1, 60, 100); len(got) != 1 {
		t.Errorf("another channel played %v, want first", got)
	}
	if got := wtPlay(e, 0, 60, 100); len(got) != 1 {
		t.Errorf("retriggered key played %v, want first", got)
	}
}

func TestWavetableSelectControllerGates(t *testing.T) {
	sel := Selection{CC: []CCRange{{CC: 1, Lo: 64, Hi: 127}, {CC: 74, Lo: 0, Hi: 10}}}
	tests := []struct {
		cc1, cc74 uint8
		want      bool
	}{
		{100, 5, true},
		{64, 10, true},
		{63, 5, false},
		{100, 11, false},
	}
	for _, tt := range tests {
		e := wtSelEngine(wtSelRegion(sel))
		e.params[0].cc[1], e.params[0].cc[74] = tt.cc1, tt.cc74
		if got := len(wtPlay(e, 0, 60, 100)) == 1; got != tt.want {
			t.Errorf("cc1=%d cc74=%d plays = %v, want %v", tt.cc1, tt.cc74, got, tt.want)
		}
	}
}

func TestWavetableSelectControllerGatesThroughSynth(t *testing.T) {
	soft := wtSelRegion(Selection{CC: []CCRange{{CC: 1, Lo: 0, Hi: 63}}})
	loud := wtSelRegion(Selection{CC: []CCRange{{CC: 1, Lo: 64, Hi: 127}}})
	loud.Attenuation = 20
	format := audio.Format{RateHz: wtTestRate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	s, err := NewRenderer[float32](format, wtTestTable(wtTestPreset(soft, loud)))
	if err != nil {
		t.Fatal(err)
	}
	peak := func(msgs ...midi.Message) float64 {
		s.Reset()
		for _, m := range msgs {
			if err := s.Schedule(0, m); err != nil {
				t.Fatal(err)
			}
		}
		buf := audio.NewBuffer[float32](2, 2048)
		if _, err := s.ReadFrames(buf); err != nil {
			t.Fatal(err)
		}
		var p float64
		for _, x := range buf[0][1024:] {
			p = math.Max(p, math.Abs(float64(x)))
		}
		return p
	}
	note := midi.Message{Status: midi.NoteOn, Data1: 60, Data2: 127}
	wheel := midi.Message{Status: midi.ControlChange, Data1: 1, Data2: 100}
	low, high := peak(note), peak(wheel, note)
	if low < 0.1 || high > low/5 {
		t.Errorf("peaks = %.4f without CC 1 and %.4f with it, want the second region 20 dB down", low, high)
	}
}

// wtReleaseEngine has a release trigger region only.
func wtReleaseEngine(sel Selection, mod func(*Region)) *wtEngine {
	sel.Trigger = TriggerRelease
	r := wtSelRegion(sel)
	r.Loop = RegionLoopNone
	r.VolumeEnvelope = DAHDSR{Release: 0.05}
	if mod != nil {
		mod(&r)
	}
	return wtSelEngine(r)
}

// wtLevelAfterOff holds a key for hold seconds and returns the gain of the
// release voice just after the note off.
func wtLevelAfterOff(e *wtEngine, vel uint8, hold float64) float64 {
	e.noteOn(0, 60, vel)
	wtRender(e, int(hold*wtTestRate))
	e.noteOff(0, 60)
	l, r := wtRender(e, 64)
	return wtGain(l, r, 10)
}

func TestWavetableSelectReleaseTrigger(t *testing.T) {
	// Only the release region: nothing sounds at note on.
	e := wtReleaseEngine(Selection{}, nil)
	if p := wtPlay(e, 0, 60, 100); len(p) != 0 || e.voiceCount() != 0 {
		t.Fatalf("a release trigger region played at note on: %v", p)
	}
	before := e.stamp
	e.noteOff(0, 60)
	if got := wtStarted(e, 0, before); !slices.Equal(got, []int{0}) {
		t.Fatalf("note off started %v, want [0]", got)
	}

	// Note on velocity, not a fixed one: velocity 127 and 64 differ as the concave curve.
	hi := wtLevelAfterOff(wtReleaseEngine(Selection{}, nil), 127, 0.001)
	lo := wtLevelAfterOff(wtReleaseEngine(Selection{}, nil), 64, 0.001)
	near(t, "gain at velocity 127", hi, 1, 0.01)
	near(t, "gain at velocity 64", lo, sq(64.0/127), 0.01)

	// ReleaseDecay attenuates by dB per second held.
	slow := Selection{ReleaseDecay: 6}
	g0 := wtLevelAfterOff(wtReleaseEngine(slow, nil), 127, 0.001)
	g1 := wtLevelAfterOff(wtReleaseEngine(slow, nil), 127, 0.5)
	g2 := wtLevelAfterOff(wtReleaseEngine(slow, nil), 127, 1.5)
	if !(g0 > g1 && g1 > g2) {
		t.Fatalf("gains %.4f %.4f %.4f are not decreasing with the hold time", g0, g1, g2)
	}
	near(t, "6 dB/s over 0.5 s", g1/g0, math.Pow(10, -3.0/20), 0.01)
	near(t, "6 dB/s over 1.5 s", g2/g0, math.Pow(10, -9.0/20), 0.01)
	fast := wtLevelAfterOff(wtReleaseEngine(Selection{ReleaseDecay: 24}, nil), 127, 0.5)
	if fast >= g1 {
		t.Errorf("a larger ReleaseDecay is not quieter: %.4f against %.4f", fast, g1)
	}

	// The note on velocity must be in the region's velocity range.
	e = wtReleaseEngine(Selection{}, func(r *Region) { r.VelLo = 80 })
	e.noteOn(0, 60, 50)
	e.noteOff(0, 60)
	if e.voiceCount() != 0 {
		t.Error("a release voice started for a velocity outside the region")
	}

	// A note off without a note on starts nothing; a second note off too.
	e = wtReleaseEngine(Selection{}, nil)
	e.noteOff(0, 60)
	e.noteOn(0, 60, 100)
	e.noteOff(0, 60)
	n := e.voiceCount()
	e.noteOff(0, 60)
	if e.voiceCount() != n || n != 1 {
		t.Errorf("voices = %d then %d, want 1 and 1", n, e.voiceCount())
	}
}

func TestWavetableSelectReleaseVoiceIsNotKeyed(t *testing.T) {
	e := wtReleaseEngine(Selection{}, func(r *Region) { r.VolumeEnvelope.Release = 5 })
	e.noteOn(0, 60, 100)
	e.noteOff(0, 60)
	if e.voiceCount() != 1 {
		t.Fatal("no release voice")
	}
	e.noteOn(0, 60, 100) // a new press must not release the old voice.
	wtRender(e, 100)
	if e.voiceCount() != 1 {
		t.Errorf("voices = %d, the release voice was cut", e.voiceCount())
	}
	l, r := wtRender(e, 64)
	if g := wtGain(l, r, 10); g < 0.3 {
		t.Errorf("release voice gain = %.3f, want it playing on", g)
	}
	// A looping release voice would never end, so it releases at once.
	e = wtReleaseEngine(Selection{}, func(r *Region) { r.Loop = RegionLoopContinuous })
	e.noteOn(0, 60, 100)
	e.noteOff(0, 60)
	wtRender(e, 4410)
	if e.voiceCount() != 0 {
		t.Error("a looping release voice does not end")
	}
}

func TestWavetableSelectAttackAndReleaseTriggers(t *testing.T) {
	att := wtSelRegion(Selection{})
	att.VolumeEnvelope.Release = 0.5
	rel := wtSelRegion(Selection{Trigger: TriggerRelease})
	rel.Loop = RegionLoopNone
	e := wtSelEngine(att, rel)
	if p := wtPlay(e, 0, 60, 100); !slices.Equal(p, []int{0}) {
		t.Errorf("note on played %v, want only the attack region", p)
	}
	before := e.stamp
	e.noteOff(0, 60)
	if got := wtStarted(e, 0, before); !slices.Equal(got, []int{1}) {
		t.Errorf("note off started %v, want only the release region", got)
	}
}

// TestWavetableSelectReleaseTriggerOfRestruckKey checks that a key struck
// again while a pedal holds its note starts no release trigger at the new
// note on, and that the pedal starts one per struck note. [W] sforzando
// 1.982 renders nothing at the re-strike (-165.6 dB at 250 Hz) and two
// coherent release samples at pedal up (-7.2 dB where one is -13.2);
// liquidsfz measures -164.4 and -7.2 dB, and sfizz -11.5 dB at pedal up with
// its 4.3 dB lower level.
func TestWavetableSelectReleaseTriggerOfRestruckKey(t *testing.T) {
	att := wtSelRegion(Selection{})
	att.VolumeEnvelope.Release = 0.5
	rel := wtSelRegion(Selection{Trigger: TriggerRelease})
	rel.Loop = RegionLoopNone
	rel.VelLo = 1
	for _, keyDown := range []bool{false, true} {
		e := wtSelEngine(att, rel)
		e.noteOn(0, 60, 100)
		e.keyUp(0, 60) // up under the sustain pedal.
		before := e.stamp
		e.noteOn(0, 60, 90)
		if got := wtStarted(e, 0, before); !slices.Equal(got, []int{0}) {
			t.Fatalf("re-strike started %v, want only the attack region", got)
		}
		before = e.stamp
		want := []int{1, 1}
		if keyDown {
			e.pedalOff(0, 60) // pedal up with the key down: only the earlier note ends.
			want = []int{1}
		} else {
			e.keyUp(0, 60)
			e.noteOff(0, 60) // pedal up after the key went up again.
		}
		if got := wtStarted(e, 0, before); !slices.Equal(got, want) {
			t.Errorf("key down %v: pedal up started %v, want %v", keyDown, got, want)
		}
		before = e.stamp
		e.noteOff(0, 60)
		if keyDown {
			want = []int{1}
		} else {
			want = nil
		}
		if got := wtStarted(e, 0, before); !slices.Equal(got, want) {
			t.Errorf("key down %v: last note off started %v, want %v", keyDown, got, want)
		}
	}
}

func TestWavetableSelectExclusiveClassOnlyCutsForPlayingRegions(t *testing.T) {
	held := wtSelRegion(Selection{})
	held.ExclusiveClass = 2
	held.KeyHi = 49
	held.VolumeEnvelope.Release = 0.5
	gated := wtSelRegion(Selection{CC: []CCRange{{CC: 1, Lo: 100, Hi: 127}}})
	gated.ExclusiveClass = 2
	gated.KeyLo = 50
	rel := wtSelRegion(Selection{Trigger: TriggerRelease})
	rel.ExclusiveClass = 2
	rel.KeyLo = 50
	e := wtSelEngine(held, gated, rel)
	e.noteOn(0, 40, 100)
	wtRender(e, 1000)
	e.noteOn(0, 55, 100) // the gate is closed and the other is a release trigger: no cut.
	wtRender(e, 441)
	if e.voiceCount() != 1 {
		t.Errorf("voices = %d, want the first note still held", e.voiceCount())
	}
	e.params[0].cc[1] = 127
	e.noteOn(0, 56, 100)
	wtRender(e, 441)
	for i := range e.voices {
		if v := &e.voices[i]; v.used && v.key == 40 {
			t.Error("the playing region did not cut its class")
		}
	}
}

func TestWavetableSelectDoesNotAllocate(t *testing.T) {
	var rs []Region
	for i := 1; i <= 2; i++ {
		rs = append(rs, wtSelRegion(Selection{SeqLength: 2, SeqPosition: i, RandHi: 1,
			SwitchSet: true, SwitchLo: 0, SwitchHi: 10, SwitchDefault: OptKey{1, true},
			CC: []CCRange{{CC: 1, Lo: 0, Hi: 127}}}))
	}
	rel := wtSelRegion(Selection{Trigger: TriggerRelease, ReleaseDecay: 3})
	rel.Loop = RegionLoopNone
	rs = append(rs, rel)
	e := wtSelEngine(rs...)
	l, r := make([]float32, 256), make([]float32, 256)
	key := uint8(20)
	n := testing.AllocsPerRun(200, func() {
		e.noteOn(0, key, 100)
		e.render(l, r)
		e.noteOff(0, key)
		key = 20 + (key-19)%60
	})
	if n != 0 {
		t.Errorf("%v allocations per note on and off", n)
	}
}
