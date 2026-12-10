package sfz

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

// inputAt is the value of a modulator input for the 7 bit raw value i, as
// the synth package defines it for linear inputs and tables.
func inputAt(in synth.ModInput, i int) float64 {
	if in.Source == synth.ModSourceNone {
		return 1
	}
	var x float64
	if len(in.Table) > 0 {
		x = float64(in.Table[i])
	} else {
		x = float64(i) / 127
	}
	if in.Negative {
		x = 1 - x
	}
	if in.Bipolar {
		x = 2*x - 1
	}
	return x
}

// modAt sums the modulators of the region for dest at velocity vel, with
// every other source at the 7 bit value i of the sources it uses: here the
// modulators read one source each, so vel is the input of that source.
func modAt(t *testing.T, r synth.Region, dest synth.ModDest, i int) float64 {
	t.Helper()
	sum := 0.0
	for _, m := range r.Modulators {
		if m.Dest == dest {
			sum += m.Amount * inputAt(m.Source, i) * inputAt(m.AmountSource, i)
		}
	}
	return sum
}

// find returns the only modulator of dest with the source.
func find(t *testing.T, r synth.Region, dest synth.ModDest, src synth.ModSource, cc uint8) synth.Modulator {
	t.Helper()
	var got []synth.Modulator
	for _, m := range r.Modulators {
		if m.Dest == dest && m.Source.Source == src && m.Source.CC == cc {
			got = append(got, m)
		}
	}
	if len(got) != 1 {
		t.Fatalf("%d modulators of dest %d from source %d/%d in %+v, want 1", len(got), dest, src, cc, r.Modulators)
	}
	return got[0]
}

func TestSelection(t *testing.T) {
	tests := []struct {
		name string
		ops  string
		want synth.Selection
	}{
		{"default", "", synth.Selection{}},
		{"release", "trigger=release", synth.Selection{Trigger: synth.TriggerRelease}},
		{"release_key", "trigger=release_key", synth.Selection{Trigger: synth.TriggerReleaseKey}},
		{"first", "trigger=first", synth.Selection{Trigger: synth.TriggerFirst}},
		{"legato", "trigger=legato", synth.Selection{Trigger: synth.TriggerLegato}},
		{"attack", "trigger=attack", synth.Selection{}},
		{"round robin", "seq_length=4 seq_position=3", synth.Selection{SeqLength: 4, SeqPosition: 3}},
		{"random", "lorand=0.25 hirand=0.5", synth.Selection{RandLo: 0.25, RandHi: 0.5}},
		{"lorand only", "lorand=0.5", synth.Selection{RandLo: 0.5, RandHi: 1}},
		{"hirand only", "hirand=0.5", synth.Selection{RandHi: 0.5}},
		{"key switch", "sw_lokey=c1 sw_hikey=c2 sw_last=d1 sw_default=c1", synth.Selection{
			SwitchSet: true, SwitchLo: 24, SwitchHi: 36,
			SwitchLast: synth.OptKey{Key: 26, Set: true}, SwitchDefault: synth.OptKey{Key: 24, Set: true},
		}},
		{"down up previous", "sw_down=24 sw_up=25 sw_previous=26", synth.Selection{
			SwitchDown: synth.OptKey{Key: 24, Set: true}, SwitchUp: synth.OptKey{Key: 25, Set: true},
			SwitchPrevious: synth.OptKey{Key: 26, Set: true},
		}},
		{"cc ranges", "locc74=10 hicc74=90 hicc1=64 locc2=5", synth.Selection{
			CC: []synth.CCRange{{CC: 1, Lo: 0, Hi: 64}, {CC: 2, Lo: 5, Hi: 127}, {CC: 74, Lo: 10, Hi: 90}},
		}},
		{"rt_decay", "trigger=release rt_decay=6", synth.Selection{Trigger: synth.TriggerRelease, ReleaseDecay: 6}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav "+tt.ops)
			if len(rs) != 1 {
				t.Fatalf("%d regions", len(rs))
			}
			got := rs[0].Selection
			if got.Trigger != tt.want.Trigger || got.SeqLength != tt.want.SeqLength || got.SeqPosition != tt.want.SeqPosition ||
				got.RandLo != tt.want.RandLo || got.RandHi != tt.want.RandHi || got.SwitchSet != tt.want.SwitchSet ||
				got.SwitchLo != tt.want.SwitchLo || got.SwitchHi != tt.want.SwitchHi || got.SwitchLast != tt.want.SwitchLast ||
				got.SwitchDefault != tt.want.SwitchDefault || got.SwitchDown != tt.want.SwitchDown ||
				got.SwitchUp != tt.want.SwitchUp || got.SwitchPrevious != tt.want.SwitchPrevious ||
				got.ReleaseDecay != tt.want.ReleaseDecay || len(got.CC) != len(tt.want.CC) {
				t.Fatalf("selection %+v, want %+v", got, tt.want)
			}
			for i := range got.CC {
				if got.CC[i] != tt.want.CC[i] {
					t.Errorf("CC[%d] = %+v, want %+v", i, got.CC[i], tt.want.CC[i])
				}
			}
			if len(info.Unsupported) != 0 || len(info.Approximated) != 0 {
				t.Errorf("reports: %v %v", info.Unsupported, info.Approximated)
			}
		})
	}
}

func TestSelectionWithoutSwitchRange(t *testing.T) {
	rs, info := regions(t, "<region> sample=a.wav sw_last=36 trigger=bogus")
	if rs[0].Selection.SwitchSet || rs[0].Selection.SwitchLast.Set {
		t.Errorf("selection %+v", rs[0].Selection)
	}
	if info.Unsupported["sw_last without sw_lokey"] != 1 || info.Unsupported["trigger=bogus"] != 1 {
		t.Errorf("unsupported: %v", info.Unsupported)
	}
}

// Release regions and alternatives are built, with their conditions.
func TestAlternativesAndReleaseAreBuilt(t *testing.T) {
	rs, info := regions(t, `
<group> seq_length=3
<region> sample=a.wav seq_position=1
<region> sample=a.wav seq_position=2
<region> sample=a.wav seq_position=3
<group> lorand=0 hirand=0.5 key=70
<region> sample=a.wav
<group> lorand=0.5 hirand=1 key=70
<region> sample=a.wav
<group> trigger=release
<region> sample=a.wav
`)
	if len(rs) != 6 || info.Regions != 6 {
		t.Fatalf("%d regions", len(rs))
	}
	if rs[2].Selection.SeqPosition != 3 || rs[4].Selection.RandLo != 0.5 || rs[5].Selection.Trigger != synth.TriggerRelease {
		t.Errorf("selections: %+v %+v %+v", rs[2].Selection, rs[4].Selection, rs[5].Selection)
	}
	if len(info.Unsupported) != 0 || len(info.Approximated) != 0 {
		t.Errorf("reports: %v %v", info.Unsupported, info.Approximated)
	}
}

func TestAmpVelocity(t *testing.T) {
	atten := func(gain float64) float64 { return -20 * math.Log10(gain) }
	tests := []struct {
		name      string
		ops       string
		noDefault bool
		mod       bool
		gain      func(v int) float64 // nil when no modulator.
	}{
		{"default", "", false, false, nil},
		{"veltrack 100", "amp_veltrack=100", false, false, nil},
		{"flat", "amp_veltrack=0", true, false, nil},
		{"half", "amp_veltrack=50", true, true, func(v int) float64 {
			x := float64(v) / 127
			return 0.5 + 0.5*x*x
		}},
		// sforzando 1.982 (tag W: sfizz and liquidsfz renders agree):
		// 1-g(v) at -100, -7.36, -2.55 and -0.57 dB at 96, 64 and 32, and
		// half of that gain at -50, -13.4, -8.6 and -6.6 dB.
		{"reversed", "amp_veltrack=-100", true, true, func(v int) float64 {
			x := float64(v) / 127
			return 1 - x*x
		}},
		{"reversed half", "amp_veltrack=-50", true, true, func(v int) float64 {
			x := float64(v) / 127
			return 0.5 * (1 - x*x)
		}},
		{"points", "amp_velcurve_1=0.1 amp_velcurve_64=0.5 amp_velcurve_127=1", true, true, func(v int) float64 {
			switch {
			case v == 0:
				return 0.1
			case v <= 64:
				return 0.1 + 0.4*float64(v-1)/63
			}
			return 0.5 + 0.5*float64(v-64)/63
		}},
		{"points default ends", "amp_velcurve_64=0.5", true, true, func(v int) float64 {
			if v <= 64 {
				return 0.5 * float64(v) / 64
			}
			return 0.5 + 0.5*float64(v-64)/63
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav "+tt.ops)
			r := rs[0]
			if r.NoDefaultVelocity != tt.noDefault {
				t.Errorf("NoDefaultVelocity = %v", r.NoDefaultVelocity)
			}
			if tt.gain == nil {
				if len(r.Modulators) != 0 {
					t.Errorf("modulators %+v", r.Modulators)
				}
			} else {
				m := find(t, r, synth.ModDestAttenuation, synth.ModSourceVelocity, 0)
				if len(m.Source.Table) != 128 {
					t.Fatalf("table has %d values", len(m.Source.Table))
				}
				for v := 1; v < 128; v++ {
					want := math.Min(atten(tt.gain(v)), 100)
					if got := modAt(t, r, synth.ModDestAttenuation, v); math.Abs(got-want) > 1e-4 {
						t.Fatalf("attenuation at velocity %d = %v dB, want %v", v, got, want)
					}
				}
			}
			if len(info.Unsupported) != 0 || len(info.Approximated) != 0 {
				t.Errorf("reports: %v %v", info.Unsupported, info.Approximated)
			}
		})
	}
}

func TestVelocityToFilterAndPitch(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav cutoff=1000 fil_veltrack=1200 pitch_veltrack=-300
<region> sample=a.wav cutoff=1000
<region> sample=a.wav fil_veltrack=1200
`)
	m := find(t, rs[0], synth.ModDestFilterCutoff, synth.ModSourceVelocity, 0)
	if m.Amount != 1200 || len(m.Source.Table) != 0 || m.Source.Negative || m.Source.Curve != synth.ModCurveLinear {
		t.Errorf("cutoff modulator %+v", m)
	}
	p := find(t, rs[0], synth.ModDestPitch, synth.ModSourceVelocity, 0)
	if p.Amount != -300 {
		t.Errorf("pitch modulator %+v", p)
	}
	near(t, "cutoff at 0", modAt(t, rs[0], synth.ModDestFilterCutoff, 0), 0)
	near(t, "cutoff at 127", modAt(t, rs[0], synth.ModDestFilterCutoff, 127), 1200)
	near(t, "plain filter at 127", modAt(t, rs[1], synth.ModDestFilterCutoff, 127), 0)
	// Without a cutoff there is no filter, and the opcode is reported.
	if len(rs[2].Modulators) != 0 || info.Unsupported["fil_veltrack"] != 1 {
		t.Errorf("modulators %+v, unsupported %v", rs[2].Modulators, info.Unsupported)
	}
	if len(info.Approximated) != 0 {
		t.Errorf("approximated: %v", info.Approximated)
	}
}

func TestVel2Envelopes(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav ampeg_attack=0.1 ampeg_vel2attack=0.3 ampeg_release=1 ampeg_vel2release=-0.5
<region> sample=a.wav pitcheg_vel2depth=1200 pitcheg_decay=1 pitcheg_vel2decay=1 pitcheg_sustain=20 pitcheg_vel2sustain=40
<region> sample=a.wav cutoff=2000 fileg_depth=100 fileg_vel2depth=-100 fileg_vel2attack=1
`)
	r := rs[0]
	near(t, "attack", r.VolumeEnvelope.Attack, 0.1)
	near(t, "attack at 127", modAt(t, r, synth.ModDestVolAttack, 127), timecents(0.4)-timecents(0.1))
	near(t, "attack at 64", modAt(t, r, synth.ModDestVolAttack, 64), timecents(0.1+0.3*64.0/127)-timecents(0.1))
	near(t, "release at 127", modAt(t, r, synth.ModDestVolRelease, 127), timecents(0.5)-timecents(1))

	r = rs[1]
	near(t, "pitcheg depth at 127", modAt(t, r, synth.ModDestModEnvToPitch, 127), 1200)
	near(t, "mod decay at 127", modAt(t, r, synth.ModDestModDecay, 127), timecents(2)-timecents(1))
	near(t, "mod sustain at 127", modAt(t, r, synth.ModDestModSustain, 127), 0.4)
	near(t, "mod sustain base", r.ModulationEnvelope.Sustain, 0.2)

	r = rs[2]
	near(t, "fileg depth", r.ModEnvToFilter, 100)
	near(t, "fileg depth at 127", modAt(t, r, synth.ModDestModEnvToFilter, 127), -100)
	near(t, "fileg attack at 127", modAt(t, r, synth.ModDestModAttack, 127), timecents(1)-timecents(0))
	if len(info.Unsupported) != 0 || len(info.Approximated) != 0 {
		t.Errorf("reports: %v %v", info.Unsupported, info.Approximated)
	}
}

func TestKeytrack(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav amp_keytrack=-0.5 amp_keycenter=c4 volume=-60
<region> sample=a.wav cutoff=1000 fil_keytrack=100 fil_keycenter=48
<region> sample=a.wav amp_keytrack=2
`)
	// Gain falls 0.5 dB per key above the center: attenuation rises.
	near(t, "amp at 72", modAt(t, rs[0], synth.ModDestAttenuation, 72), 6)
	near(t, "amp at 60", modAt(t, rs[0], synth.ModDestAttenuation, 60), 0)
	near(t, "amp at 48", modAt(t, rs[0], synth.ModDestAttenuation, 48), -6)
	near(t, "filter at 60", modAt(t, rs[1], synth.ModDestFilterCutoff, 60), 1200)
	near(t, "filter at 36", modAt(t, rs[1], synth.ModDestFilterCutoff, 36), -1200)
	if len(info.Approximated) != 0 || len(info.Unsupported) != 0 {
		t.Errorf("reports: %v %v", info.Approximated, info.Unsupported)
	}
}

func TestBend(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav bend_up=200 bend_down=-200
<region> sample=a.wav bend_up=1200 bend_down=-100
`)
	if len(rs[0].Modulators) != 0 {
		t.Errorf("default bend gives %+v", rs[0].Modulators)
	}
	// The engine adds 200 cents at the top and -200 at the bottom.
	near(t, "top", modAt(t, rs[1], synth.ModDestPitch, 127), 1000*(1))
	near(t, "bottom", modAt(t, rs[1], synth.ModDestPitch, 0), 100)
	near(t, "center", modAt(t, rs[1], synth.ModDestPitch, 64), 0)
	if len(info.Unsupported) != 0 {
		t.Errorf("unsupported: %v", info.Unsupported)
	}
}

func TestCCModulators(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav cutoff=1000 cutoff_oncc74=2400 resonance_cc71=6
<region> sample=a.wav volume_oncc7=-12 pan_oncc10=50 tune_oncc1=100 pitch_oncc2=-50 offset_oncc3=20
<region> sample=a.wav volume_oncc7=6
<region> sample=a.wav pitchlfo_depth_oncc1=30 pitchlfo_freq=5 amplfo_depth_oncc2=3 amplfo_freq=2 fillfo_depth_oncc3=600 fillfo_freq=2
<region> sample=a.wav pitcheg_depth_oncc1=1200 pitcheg_attack=0.2 fileg_depth_oncc2=-300
<region> sample=a.wav cutoff_oncc74=1000
`)
	r := rs[0]
	m := find(t, r, synth.ModDestFilterCutoff, synth.ModSourceCC, 74)
	if m.Amount != 2400 || len(m.Source.Table) != 0 || m.Source.Bipolar {
		t.Errorf("cutoff modulator %+v", m)
	}
	if q := find(t, r, synth.ModDestFilterQ, synth.ModSourceCC, 71); q.Amount != 6 {
		t.Errorf("resonance modulator %+v", q)
	}

	r = rs[1]
	if v := find(t, r, synth.ModDestAttenuation, synth.ModSourceCC, 7); v.Amount != 12 {
		t.Errorf("volume -12 dB makes amount %v, want +12 dB of attenuation", v.Amount)
	}
	if v := find(t, rs[2], synth.ModDestAttenuation, synth.ModSourceCC, 7); v.Amount != -6 {
		t.Errorf("volume +6 dB makes amount %v, want -6 dB of attenuation", v.Amount)
	}
	if p := find(t, r, synth.ModDestPan, synth.ModSourceCC, 10); p.Amount != 0.5 {
		t.Errorf("pan modulator %+v", p)
	}
	if p := find(t, r, synth.ModDestPitch, synth.ModSourceCC, 1); p.Amount != 100 {
		t.Errorf("tune modulator %+v", p)
	}
	if p := find(t, r, synth.ModDestPitch, synth.ModSourceCC, 2); p.Amount != -50 {
		t.Errorf("pitch modulator %+v", p)
	}
	if p := find(t, r, synth.ModDestSampleStart, synth.ModSourceCC, 3); p.Amount != 20 {
		t.Errorf("offset modulator %+v", p)
	}

	r = rs[3]
	find(t, r, synth.ModDestVibLFOToPitch, synth.ModSourceCC, 1)
	find(t, r, synth.ModDestModLFOToVolume, synth.ModSourceCC, 2)
	find(t, r, synth.ModDestModLFOToFilter, synth.ModSourceCC, 3)
	if r.VibratoLFO.Frequency != 5 || r.ModulationLFO.Frequency != 2 {
		t.Errorf("LFOs %+v %+v", r.VibratoLFO, r.ModulationLFO)
	}

	r = rs[4]
	find(t, r, synth.ModDestModEnvToPitch, synth.ModSourceCC, 1)
	find(t, r, synth.ModDestModEnvToFilter, synth.ModSourceCC, 2)
	near(t, "mod attack", r.ModulationEnvelope.Attack, 0.2)

	// No cutoff, no filter: the opcode is reported.
	if len(rs[5].Modulators) != 0 || info.Unsupported["cutoff_oncc74"] != 1 {
		t.Errorf("modulators %+v, unsupported %v", rs[5].Modulators, info.Unsupported)
	}
	if len(info.Approximated) != 0 {
		t.Errorf("approximated: %v", info.Approximated)
	}
}

func TestCCAmplitudeAndEnvelopes(t *testing.T) {
	rs, _ := regions(t, `
<region> sample=a.wav amplitude=50 amplitude_oncc7=50 ampeg_attack=0.1 ampeg_attack_oncc1=0.9 ampeg_sustaincc2=-50
`)
	r := rs[0]
	// amplitude_oncc7=50 multiplies the gain by 50 percent times CC/127:
	// sforzando 1.982 plays 0.5 at 127, 0.25 at 64 and silence at 0 (tag
	// C: matches the sforzando render, and sfizz agrees).
	near(t, "amplitude at 127", modAt(t, r, synth.ModDestAttenuation, 127), 20*math.Log10(2))
	near(t, "amplitude at 0", modAt(t, r, synth.ModDestAttenuation, 0), 144)
	if got := modAt(t, r, synth.ModDestAttenuation, 64); math.Abs(got-11.97) > 0.02 {
		t.Errorf("amplitude at 64 = %.2f dB, sforzando 11.97", got)
	}
	near(t, "attack at 127", modAt(t, r, synth.ModDestVolAttack, 127), timecents(1)-timecents(0.1))
	near(t, "sustain at 127", modAt(t, r, synth.ModDestVolSustain, 127), 20*math.Log10(2))
	near(t, "region attenuation", r.Attenuation, 20*math.Log10(2))
}

func TestExtendedControllers(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav tune_oncc129=100 tune_oncc130=200 tune_oncc131=300 tune_oncc133=400 tune_oncc128=500 tune_oncc132=600
`)
	r := rs[0]
	find(t, r, synth.ModDestPitch, synth.ModSourceChannelPressure, 0)
	find(t, r, synth.ModDestPitch, synth.ModSourcePolyPressure, 0)
	find(t, r, synth.ModDestPitch, synth.ModSourceVelocity, 0)
	find(t, r, synth.ModDestPitch, synth.ModSourceKey, 0)
	if m := find(t, r, synth.ModDestPitch, synth.ModSourcePitchWheel, 0); !m.Source.Bipolar || m.Amount != 500 {
		t.Errorf("pitch bend modulator %+v", m)
	}
	if info.Unsupported["tune_oncc132"] != 1 {
		t.Errorf("unsupported: %v", info.Unsupported)
	}
}

// TestBuiltinBipolarCurve checks curve 1 against sforzando 1.982, tag C
// (matches the sforzando render): volume_oncc1=12 volume_curvecc1=1 adds
// -12, 0 and +12 dB at CC 0, 64 and 127.
func TestBuiltinBipolarCurve(t *testing.T) {
	rs, _ := regions(t, "<region> sample=a.wav volume_oncc1=12 volume_curvecc1=1")
	for cc, want := range map[int]float64{0: 12, 64: 0, 127: -12} {
		if got := modAt(t, rs[0], synth.ModDestAttenuation, cc); math.Abs(got-want) > 1e-4 {
			t.Errorf("attenuation at CC %d: %.4f dB, sforzando %.0f", cc, got, want)
		}
	}
}

func TestCurves(t *testing.T) {
	rs, info := regions(t, `
<curve> curve_index=7 v000=0 v064=0.25 v127=1
<curve> curve_index=8 v000=-1 v127=1
<region> sample=a.wav cutoff=1000 cutoff_oncc74=1000 cutoff_curvecc74=7
<region> sample=a.wav pan_oncc10=100 pan_curvecc10=8 pan_smoothcc10=20
<region> sample=a.wav tune_oncc1=1200 tune_curvecc1=2
<region> sample=a.wav tune_oncc1=1200 tune_curvecc1=99
<region> sample=a.wav ampeg_attack_oncc1=1 ampeg_attack_curvecc1=7
`)
	m := find(t, rs[0], synth.ModDestFilterCutoff, synth.ModSourceCC, 74)
	if len(m.Source.Table) != 128 || m.Source.Bipolar {
		t.Fatalf("modulator %+v", m)
	}
	near(t, "curve at 0", float64(m.Source.Table[0]), 0)
	near(t, "curve at 64", float64(m.Source.Table[64]), 0.25)
	near(t, "curve at 127", float64(m.Source.Table[127]), 1)
	near(t, "curve at 32", float64(m.Source.Table[32]), 0.125)
	near(t, "cutoff at 64", modAt(t, rs[0], synth.ModDestFilterCutoff, 64), 250)

	// A curve below zero is a bipolar table.
	p := find(t, rs[1], synth.ModDestPan, synth.ModSourceCC, 10)
	if !p.Source.Bipolar {
		t.Fatalf("modulator %+v", p)
	}
	near(t, "pan at 0", modAt(t, rs[1], synth.ModDestPan, 0), -1)
	near(t, "pan at 127", modAt(t, rs[1], synth.ModDestPan, 127), 1)
	if info.Approximated["pan_smoothcc10"] != 1 {
		t.Errorf("approximated: %v", info.Approximated)
	}

	// Predefined curve 2 is inverted.
	near(t, "inverted at 0", modAt(t, rs[2], synth.ModDestPitch, 0), 1200)
	near(t, "inverted at 127", modAt(t, rs[2], synth.ModDestPitch, 127), 0)

	// An unknown curve is reported, and the controller stays linear.
	if info.Unsupported["tune_curvecc1"] != 1 {
		t.Errorf("unsupported: %v", info.Unsupported)
	}
	near(t, "unknown curve at 127", modAt(t, rs[3], synth.ModDestPitch, 127), 1200)

	// Non linear destinations apply the curve before their own mapping.
	near(t, "attack at 64", modAt(t, rs[4], synth.ModDestVolAttack, 64), timecents(0.25)-timecents(0))
}
