package sfz

import (
	"math"
	"testing"
)

// TestAmpEnvelopeShape checks the decay and release of ampeg against
// sforzando 1.982 (ARIA engine), the SFZ authority. Tag C: matches the
// sforzando render; sfizz and liquidsfz decay exponentially with other
// constants. The expected levels are its renders of ampeg_decay=1 with
// sustain 10 and 50 percent and of ampeg_release=1 (48 kHz, 4 ms windows,
// dB relative to the same region without envelope), not values of our
// model.
func TestAmpEnvelopeShape(t *testing.T) {
	ref := powerDB(renderSFZ(t, "<region> "+sineLoop, 1, noteOn(0, 69, 127)), 0.3, 0.8)
	cases := []struct {
		name, opcodes string
		off           float64
		want          map[float64]float64 // seconds: dB
	}{
		{"decay 1 s to sustain 10%", "ampeg_decay=1 ampeg_sustain=10", 2,
			map[float64]float64{0.025: -2.21, 0.075: -6.38, 0.125: -10.08, 0.175: -13.15, 0.35: -18.71, 1.0: -20.00}},
		{"decay 1 s to sustain 50%", "ampeg_decay=1 ampeg_sustain=50", 2,
			map[float64]float64{0.025: -1.96, 0.075: -4.35, 0.125: -5.39, 0.175: -5.79}},
		{"decay 1 s to sustain 0", "ampeg_decay=1 ampeg_sustain=0", 2,
			map[float64]float64{0.025: -2.25, 0.125: -11.25, 0.25: -22.50, 0.5: -45.05}},
		// Note off at 0.5 s: about 90 dB per release time, from any level.
		{"release 1 s", "ampeg_release=1", 0.5,
			map[float64]float64{0.6: -9.00, 0.7: -18.00, 0.8: -27.00, 0.9: -36.01}},
		{"release 1 s from sustain 10%", "ampeg_sustain=10 ampeg_release=1", 0.5,
			map[float64]float64{0.6: -29.00, 0.8: -47.00}},
	}
	for _, c := range cases {
		b := renderSFZ(t, "<region> "+sineLoop+" "+c.opcodes, 1.2, noteOn(0, 69, 127), noteOff(c.off, 69))
		for at, want := range c.want {
			if got := windowDB(b, at) - ref; math.Abs(got-want) > 0.3 {
				t.Errorf("%s at %.3f s: %.2f dB, sforzando %.2f", c.name, at, got, want)
			}
		}
	}
}

// TestFilterResonance checks the two pole filters with resonance against
// sforzando 1.982, tag C: matches the sforzando render. The expected
// values are its renders of a looped 1 kHz sine at keys 69, 63 and 57
// (1000, 707 and 500 Hz) through cutoff=1000 (48 kHz), in dB re the same
// notes without filter.
func TestFilterResonance(t *testing.T) {
	for _, c := range []struct {
		filter string
		key    uint8
		want   float64
	}{
		{"lpf_2p cutoff=1000 resonance=12", 69, 12.12},
		{"lpf_2p cutoff=1000 resonance=12", 63, 5.51},
		{"lpf_2p cutoff=1000 resonance=12", 57, 2.38},
		{"lpf_2p cutoff=1000 resonance=24", 69, 24.15},
		{"lpf_2p cutoff=1000 resonance=6", 69, 6.06},
		{"hpf_2p cutoff=1000 resonance=6", 69, 6.06},
		{"hpf_2p cutoff=1000 resonance=6", 57, -10.02},
		{"bpf_2p cutoff=1000 resonance=6", 63, -4.81},
		{"bpf_2p cutoff=1000 resonance=6", 57, -10.05},
		{"brf_2p cutoff=1000 resonance=6", 63, -1.74},
		{"brf_2p cutoff=1000 resonance=6", 57, -0.45},
	} {
		play := func(opcodes string) float64 {
			return powerDB(renderSFZ(t, "<region> "+sineLoop+" "+opcodes, 0.7, noteOn(0, c.key, 127)), 0.3, 0.7)
		}
		if got := play("fil_type="+c.filter) - play(""); math.Abs(got-c.want) > 0.2 {
			t.Errorf("%s at key %d: %.2f dB, sforzando %.2f", c.filter, c.key, got, c.want)
		}
	}
}

// TestFourPoleFilters checks lpf_4p and hpf_4p against sforzando 1.982,
// tag W: its renders of noise through cutoff=1000 (48 kHz), with sfizz
// and liquidsfz within 0.5 dB at 2 and 4 kHz, give the four pole filters
// twice the dB of the two pole ones in every band, lpf_4p -21.72 dB at 2
// kHz and hpf_4p -21.82 dB at 500 Hz re no filter. Here a looped sine plays
// at key 81 (2 kHz) and 57 (500 Hz). The absolute bound allows twice the
// 0.3 dB by which the two pole filters here differ from sforzando there.
func TestFourPoleFilters(t *testing.T) {
	for _, c := range []struct {
		typ  string
		key  uint8
		want float64
	}{
		{"lpf", 81, -21.72},
		{"hpf", 57, -21.82},
	} {
		play := func(opcodes string) float64 {
			return powerDB(renderSFZ(t, "<region> "+sineLoop+" "+opcodes, 0.7, noteOn(0, c.key, 127)), 0.3, 0.7)
		}
		dry := play("")
		two := play("cutoff=1000 fil_type="+c.typ+"_2p") - dry
		four := play("cutoff=1000 fil_type="+c.typ+"_4p") - dry
		if math.Abs(four-2*two) > 0.1 || math.Abs(four-c.want) > 0.8 {
			t.Errorf("%s_4p at key %d: %.2f dB (2p %.2f), sforzando %.2f, twice the 2p", c.typ, c.key, four, two, c.want)
		}
	}
}

// TestSilentRegionCuts checks a region that does not play: "A region which
// does not play is still triggered" (sfzformat.com end, tag S), and
// sforzando 1.982 cuts the off_by group with an end=-1 or amplitude=0
// region of that group (tag W: sforzando 1.982, sfizz and liquidsfz render
// the held 1 kHz region silent after the silent region's note at 0.5 s).
func TestSilentRegionCuts(t *testing.T) {
	for _, silent := range []string{"end=-1", "amplitude=0"} {
		b := renderSFZ(t, "<region> "+sineLoop+" key=69 group=1 off_by=2 ampeg_release=0.01\n<region> "+sineLoop+" key=71 group=2 "+silent,
			1.5, noteOn(0, 69, 127), noteOn(0.5, 71, 127))
		if before, after := powerDB(b, 0.2, 0.4), powerDB(b, 0.8, 1.4); before < -30 || after > -100 {
			t.Errorf("%s: %.1f dB before the cut, %.1f dB after, want silent after", silent, before, after)
		}
	}
}

// TestNoDefaultModWheel checks that CC 1 adds no vibrato: sforzando 1.982
// plays a plain region at CC 1 = 127 at 0.0 cents in every 20 ms window
// from 0.2 to 0.7 s (tag W: sfizz and liquidsfz renders agree).
func TestNoDefaultModWheel(t *testing.T) {
	b := renderSFZ(t, "<region> "+sineLoop, 0.8, ctrl(0, 1, 127), noteOn(0.05, 69, 127))
	for at := 0.2; at <= 0.7; at += 0.05 {
		if got := centsAt(b, at-0.01, at+0.01); math.Abs(got) > 0.5 {
			t.Errorf("CC 1 = 127 at %.2f s: %.1f cents, sforzando 0.0", at, got)
		}
	}
}

// TestPositiveGain checks gains above 0 dB. volume: "range is -144.6 to 6"
// (sfzformat.com, tag S); sforzando 1.982 renders volume=6 at +6.00 dB
// (tag W: sfizz and liquidsfz renders agree) and amp_keytrack=-1
// amp_keycenter=69 at key 57 at +11.99 dB (tag C: matches the sforzando
// render; sfizz +12.00, liquidsfz has no amp_keytrack), both re the plain
// region.
func TestPositiveGain(t *testing.T) {
	level := func(opcodes string, key uint8) float64 {
		return powerDB(renderSFZ(t, "<region> "+sineLoop+" "+opcodes, 0.7, noteOn(0, key, 127)), 0.3, 0.7)
	}
	if got := level("volume=6", 69) - level("", 69); math.Abs(got-6) > 0.05 {
		t.Errorf("volume=6: %.2f dB, want +6", got)
	}
	if got := level("amp_keytrack=-1 amp_keycenter=69", 57) - level("", 57); math.Abs(got-11.99) > 0.05 {
		t.Errorf("amp_keytrack=-1 twelve keys below the centre: %.2f dB, sforzando +11.99", got)
	}
}

// TestV1LFOShape checks the SFZ v1 LFOs against sforzando 1.982, tag W
// (sfizz and liquidsfz renders agree, 48 kHz): amplfo is a sine,
// as the lfoN_wave page says of the SFZ1 LFOs in ARIA (tag S), and
// pitchlfo_fade grows the depth linearly. Levels are dB re the plain region
// over 8 ms; pitches are cents over 20 ms.
func TestV1LFOShape(t *testing.T) {
	ref := powerDB(renderSFZ(t, "<region> "+sineLoop, 0.7, noteOn(0, 69, 127)), 0.3, 0.7)
	b := renderSFZ(t, "<region> "+sineLoop+" volume=-12 amplfo_freq=1 amplfo_depth=6", 0.8, noteOn(0, 69, 127))
	for at, want := range map[float64]float64{0.0625: -9.70, 0.125: -7.80, 0.1875: -6.50, 0.25: -6.00, 0.5625: -14.30, 0.6875: -17.50} {
		if got := powerDB(b, at-0.004, at+0.004) - ref; math.Abs(got-want) > 0.3 {
			t.Errorf("amplfo at %.4f s: %.2f dB, sforzando %.2f", at, got, want)
		}
	}
	b = renderSFZ(t, "<region> "+sineLoop+" pitchlfo_freq=2 pitchlfo_depth=1200 pitchlfo_fade=1", 1.2, noteOn(0, 69, 127))
	for at, want := range map[float64]float64{0.0625: 57.0, 0.1875: 155.4, 0.3125: -276.6, 0.4375: -359.1, 1.0625: 871.7} {
		if got := centsAt(b, at-0.01, at+0.01); math.Abs(got-want) > 30 {
			t.Errorf("pitchlfo_fade at %.4f s: %.1f cents, sforzando %.1f", at, got, want)
		}
	}
}

// TestOneShot checks loop_mode=one_shot: "the sample will play from start
// to end, ignoring note off" (sfzformat.com loop_mode, tag S). sforzando
// 1.982 holds the level of a 1 s sample to its end after a note off at 0.1
// s (tag W: sfizz and liquidsfz renders agree; -9.0 dB at 0.05 to 0.9 s,
// silent at 1.0 s).
func TestOneShot(t *testing.T) {
	b := renderSFZ(t, "<region> sample=s.wav pitch_keycenter=69 loop_mode=one_shot", 1.2, noteOn(0, 69, 127), noteOff(0.1, 69))
	ref := powerDB(b, 0.02, 0.08)
	for _, at := range []float64{0.3, 0.7, 0.9} {
		if got := powerDB(b, at, at+0.05) - ref; math.Abs(got) > 0.1 {
			t.Errorf("at %.1f s: %.2f dB re the start, sforzando 0", at, got)
		}
	}
	if got := powerDB(b, 1.05, 1.15); got > -100 {
		t.Errorf("after the sample end: %.1f dB, want silence", got)
	}
}

// TestPitchEnvelopeShape checks the pitcheg decay and release against
// sforzando 1.982, tag C: matches the sforzando render. The expected values
// are cents of a 1 kHz sine over 20 ms in its renders of pitcheg_decay=1
// with sustain 0 and 50 and of pitcheg_release=1. fileg shares the
// envelope. The tolerance of 20 cents
// covers sforzando running about 2 ms ahead at the start of each stage.
func TestPitchEnvelopeShape(t *testing.T) {
	cases := []struct {
		name, opcodes string
		off           float64
		want          map[float64]float64 // seconds: cents
	}{
		{"decay 1 s to sustain 0", "pitcheg_decay=1 pitcheg_sustain=0", 2,
			map[float64]float64{0.05: 703.6, 0.25: 88.5, 0.5: 6.6}},
		{"decay 1 s to sustain 50", "pitcheg_decay=1 pitcheg_sustain=50", 2,
			map[float64]float64{0.05: 804.1, 0.1: 671.6, 0.25: 603.2}},
		{"release 1 s", "ampeg_release=3 pitcheg_release=1", 0.5,
			map[float64]float64{0.55: 698.6, 0.6: 416.2, 0.75: 87.6, 1.0: 6.6}},
	}
	for _, c := range cases {
		b := renderSFZ(t, "<region> "+sineLoop+" pitcheg_depth=1200 "+c.opcodes, 1.1, noteOn(0, 69, 127), noteOff(c.off, 69))
		for at, want := range c.want {
			if got := centsAt(b, at-0.01, at+0.01); math.Abs(got-want) > 20 {
				t.Errorf("%s at %.2f s: %.1f cents, sforzando %.1f", c.name, at, got, want)
			}
		}
	}
}

// TestEnvelopeTimeFromZero checks envelope time modulators on a base time
// of 0 against sforzando 1.982, tag W (sfizz and liquidsfz renders agree,
// with ampeg_vel2attack and with ampeg_attack_oncc1): the time to reach
// -1.5 dB re the full level, 0.84 s of a linear attack of 1 s.
func TestEnvelopeTimeFromZero(t *testing.T) {
	rise := func(b [2][]float32, full float64) float64 {
		for at := 0.002; at < 1.5; at += 0.002 {
			if powerDB(b, at-0.001, at+0.001)-full > -1.5 {
				return at
			}
		}
		return math.NaN()
	}
	full := powerDB(renderSFZ(t, "<region> "+sineLoop, 0.7, noteOn(0, 69, 127)), 0.3, 0.7)
	for _, c := range []struct {
		name, opcodes string
		msgs          []timedMsg
		want          float64
	}{
		{"vel2attack=1 at velocity 127", "ampeg_attack=0 ampeg_vel2attack=1", []timedMsg{noteOn(0, 69, 127)}, 0.84},
		{"attack_oncc1=1 at CC 1 127", "ampeg_attack=0 ampeg_attack_oncc1=1", []timedMsg{ctrl(0, 1, 127), noteOn(0.1, 69, 127)}, 0.94},
	} {
		b := renderSFZ(t, "<region> "+sineLoop+" "+c.opcodes, 1.5, c.msgs...)
		if got := rise(b, full); math.Abs(got-c.want) > 0.02 {
			t.Errorf("%s: -1.5 dB at %.3f s, sforzando %.2f", c.name, got, c.want)
		}
	}
}

// TestFullScaleInputs checks that velocity and controllers reach the full
// opcode value at 127, "velocity / 127" (sfzformat.com vel2 opcodes, tag
// S): sforzando 1.982 plays pitch_veltrack=1200 at velocity 127 and
// pitch_oncc1=1200 at CC 1 127 at 1200.0 cents and volume_oncc1=-12 at
// -12.00 dB (tag W: sfizz and liquidsfz renders agree).
func TestFullScaleInputs(t *testing.T) {
	b := renderSFZ(t, "<region> "+sineLoop+" pitch_veltrack=1200", 0.7, noteOn(0.1, 69, 127))
	if got := centsAt(b, 0.3, 0.7); math.Abs(got-1200) > 0.5 {
		t.Errorf("pitch_veltrack=1200 at velocity 127: %.1f cents, sforzando 1200.0", got)
	}
	b = renderSFZ(t, "<region> "+sineLoop+" pitch_oncc1=1200", 0.7, ctrl(0, 1, 127), noteOn(0.1, 69, 127))
	if got := centsAt(b, 0.3, 0.7); math.Abs(got-1200) > 0.5 {
		t.Errorf("pitch_oncc1=1200 at CC 127: %.1f cents, sforzando 1200.0", got)
	}
	ref := powerDB(renderSFZ(t, "<region> "+sineLoop, 0.7, noteOn(0, 69, 127)), 0.3, 0.7)
	b = renderSFZ(t, "<region> "+sineLoop+" volume_oncc1=-12", 0.7, ctrl(0, 1, 127), noteOn(0, 69, 127))
	if got := powerDB(b, 0.3, 0.7) - ref; math.Abs(got+12) > 0.02 {
		t.Errorf("volume_oncc1=-12 at CC 127: %.2f dB, sforzando -12.00", got)
	}
}

// TestReleaseKeyIgnoresPedal checks trigger=release_key: "Region will play
// on note-off. Ignores sustain pedal." (sfzformat.com trigger, tag S).
// sforzando 1.982 starts it at the key's note off at 0.5 s with the pedal
// down until 1.5 s, and so does sfizz; trigger=release waits for the pedal.
func TestReleaseKeyIgnoresPedal(t *testing.T) {
	for _, c := range []struct {
		trigger     string
		early, late bool // sound at 0.6 s, at 1.6 s.
	}{
		{"release_key", true, false},
		{"release", false, true},
	} {
		b := renderSFZ(t, "<region> sample=s.wav pitch_keycenter=69 ampeg_release=0.01 end=11999 trigger="+c.trigger, 1.8,
			ctrl(0, 64, 127), noteOn(0.1, 69, 127), noteOff(0.5, 69), ctrl(1.5, 64, 0))
		if got := powerDB(b, 0.55, 0.65) > -40; got != c.early {
			t.Errorf("%s: sound after the note off %v, want %v", c.trigger, got, c.early)
		}
		if got := powerDB(b, 1.55, 1.65) > -40; got != c.late {
			t.Errorf("%s: sound after the pedal up %v, want %v", c.trigger, got, c.late)
		}
	}
}

// TestNoteOffDuringDelay checks the delay page: "If the region receives a
// note-off message before delay time, the region won't play"
// (sfzformat.com, tag S). sforzando 1.982 plays nothing for delay=0.5 with
// the note off at 0.2 s, and neither does sfizz.
func TestNoteOffDuringDelay(t *testing.T) {
	b := renderSFZ(t, "<region> "+sineLoop+" delay=0.5", 1, noteOn(0, 69, 127), noteOff(0.2, 69))
	if got := powerDB(b, 0, 1); got > -100 {
		t.Errorf("level %.1f dB, sforzando silent", got)
	}
}

// TestNoDefaultExpression checks that CC 11 does not change the level by
// default: sforzando 1.982 keeps 0.00 dB at CC 11 = 64 and 0 (tag C:
// matches the sforzando render; liquidsfz agrees, sfizz applies it).
func TestNoDefaultExpression(t *testing.T) {
	ref := powerDB(renderSFZ(t, "<region> "+sineLoop, 0.7, noteOn(0, 69, 127)), 0.3, 0.7)
	for _, cc := range []uint8{64, 0} {
		b := renderSFZ(t, "<region> "+sineLoop, 0.7, ctrl(0, 11, cc), noteOn(0, 69, 127))
		if got := powerDB(b, 0.3, 0.7) - ref; math.Abs(got) > 0.01 {
			t.Errorf("CC 11 = %d: %.2f dB, sforzando 0.00", cc, got)
		}
	}
}
