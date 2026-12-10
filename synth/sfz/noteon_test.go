package sfz

import (
	"math"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func TestNoteOnControllerLoad(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		want      synth.Modulator
	}{
		{"delay_ccN", "delay_cc20=0.5", synth.Modulator{Dest: synth.ModDestDelay, Amount: 0.5}},
		{"delay_onccN", "delay_oncc20=0.5", synth.Modulator{Dest: synth.ModDestDelay, Amount: 0.5}},
		{"lfo delay", "lfo02_freq=3 lfo02_delay_oncc20=0.5", synth.Modulator{Dest: synth.ModDestLFODelay, DestIndex: 1, Amount: 0.5}},
		{"lfo fade", "lfo01_freq=3 lfo01_fade_oncc20=0.5", synth.Modulator{Dest: synth.ModDestLFOFade, Amount: 0.5}},
		{"lfo phase", "lfo01_freq=3 lfo01_phase_oncc20=0.25", synth.Modulator{Dest: synth.ModDestLFOPhase, Amount: 0.25}},
		{"eg time", "eg01_time1=1 eg01_level1=1 eg01_pitch=100 eg01_time1_oncc20=0.5", synth.Modulator{Dest: synth.ModDestEnvelopeTime, DestPoint: 1, Amount: 0.5}},
		{"eg level", "eg01_time2=1 eg01_level2=1 eg01_pitch=100 eg01_level2_oncc20=-0.5", synth.Modulator{Dest: synth.ModDestEnvelopeLevel, DestPoint: 2, Amount: -0.5}},
		{"eg shape", "eg01_time1=1 eg01_level1=1 eg01_pitch=100 eg01_shape1_oncc20=2", synth.Modulator{Dest: synth.ModDestEnvelopeShape, DestPoint: 1, Amount: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav "+tc.ops)
			if len(info.Unsupported) != 0 {
				t.Errorf("unsupported %v", info.Unsupported)
			}
			tc.want.Source = synth.ModInput{Source: synth.ModSourceCC, CC: 20}
			for _, m := range rs[0].Modulators {
				if m.Dest == tc.want.Dest {
					if !reflect.DeepEqual(m, tc.want) {
						t.Errorf("modulator %+v, want %+v", m, tc.want)
					}
					return
				}
			}
			t.Errorf("no modulator for dest %d in %+v", tc.want.Dest, rs[0].Modulators)
		})
	}
}

func TestEGNoteOnIndexFollowsKeptEnvelopes(t *testing.T) {
	// eg01 has no destination and is not kept, so eg02 is Envelopes[0].
	rs, _ := regions(t, `<region> sample=a.wav
eg01_time1=1 eg01_level1=1 eg01_time1_oncc1=1
eg02_time1=1 eg02_level1=1 eg02_pitch=100 eg02_time1_oncc2=1`)
	r := rs[0]
	if len(r.Envelopes) != 1 {
		t.Fatalf("envelopes %+v", r.Envelopes)
	}
	for _, m := range r.Modulators {
		if m.Dest == synth.ModDestEnvelopeTime && (m.DestIndex != 0 || m.Source.CC != 2) {
			t.Errorf("modulator %+v", m)
		}
		if m.Dest == synth.ModDestEnvelopeTime && m.Source.CC == 1 {
			t.Errorf("modulator of the dropped envelope kept: %+v", m)
		}
	}
}

func TestAmpegDynamic(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		dynamic   bool
		approx    int
	}{
		{"dynamic release", "ampeg_dynamic=1 ampeg_sustain_oncc20=-50 ampeg_release_oncc20=1", true, 0},
		// The sustain keeps its note on value (sforzando), so a sustain
		// controller alone leaves nothing to follow.
		{"dynamic sustain only", "ampeg_dynamic=1 ampeg_sustain_oncc20=-50", false, 0},
		// Release is taken at note off without ampeg_dynamic too (sforzando).
		{"release without ampeg_dynamic", "ampeg_sustain_oncc20=-50 ampeg_release_oncc20=1", true, 0},
		{"static", "ampeg_sustain_oncc20=-50", false, 0},
		{"off", "ampeg_dynamic=0 ampeg_sustain_oncc20=-50", false, 0},
		{"velocity stays at note on", "ampeg_dynamic=1 ampeg_vel2sustain=-50", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav ampeg_sustain=100 "+tc.ops)
			if len(info.Unsupported) != 0 {
				t.Errorf("unsupported %v", info.Unsupported)
			}
			if info.Approximated["ampeg_dynamic"] != tc.approx {
				t.Errorf("approximated %v", info.Approximated)
			}
			found := false
			for _, m := range rs[0].Modulators {
				if m.Dest == synth.ModDestVolSustain {
					found = true
				}
			}
			if !found {
				t.Error("no sustain modulator")
			}
			if rs[0].DynamicVolumeEnvelope != tc.dynamic {
				t.Errorf("DynamicVolumeEnvelope = %v, want %v", rs[0].DynamicVolumeEnvelope, tc.dynamic)
			}
		})
	}
}

// With ampeg_dynamic=1 the sustain keeps the value of the controller at
// note on (W: sforzando 1.982 renders 0.00 dB after CC1 falls from 127 to 0
// and -20.00 dB after it rises from 0 to 127, and sfizz and liquidsfz
// agree, over the sfzformat.com text).
func TestAmpegDynamicSustainKeepsNoteOnValue(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		from, to  uint8
		want      float64
	}{
		{"down", "ampeg_sustain=0 ampeg_sustain_oncc1=100", 127, 0, 0},
		{"up", "ampeg_sustain=10 ampeg_sustain_oncc1=90", 0, 127, -20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := renderSFZ(t, "<region> "+sineLoop+" ampeg_dynamic=1 "+tc.ops, 1.6,
				ctrl(0, 1, tc.from), noteOn(0.05, 69, 127), ctrl(0.8, 1, tc.to))
			full := renderSFZ(t, "<region> "+sineLoop, 0.6, noteOn(0.05, 69, 127))
			ref := powerDB(full, 0.3, 0.55)
			if got := powerDB(b, 1.0, 1.5) - ref; math.Abs(got-tc.want) > 0.1 {
				t.Errorf("sustain after the controller moved: %.2f dB, want %.2f", got, tc.want)
			}
		})
	}
}

// Without ampeg_dynamic, sforzando takes the controller of ampeg_attack,
// ampeg_hold and ampeg_decay at the start of their stage, that of
// ampeg_release at note off, and that of ampeg_delay at note on (C: matches
// the sforzando render, over the sfzformat.com text). The note starts at
// 0.05 s with CC1 at one value and CC1
// moves before the stage starts; the levels are sforzando's, in dB re the
// full level.
func TestAmpegControllersTakenAtStageStart(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		from, to  uint8
		move, off float64
		at        []float64
		want      []float64
	}{
		{"attack", "ampeg_delay=0.3 ampeg_attack=0.001 ampeg_attack_oncc1=1", 0, 127, 0.1, 2,
			[]float64{0.6, 0.9}, []float64{-12.1, -5.2}},
		{"hold", "ampeg_delay=0.3 ampeg_hold=0 ampeg_hold_oncc1=1 ampeg_decay=0.2 ampeg_sustain=10", 0, 127, 0.1, 2,
			[]float64{1.0, 1.8}, []float64{0, -20}},
		{"decay", "ampeg_attack=0.3 ampeg_decay=0.001 ampeg_decay_oncc1=1 ampeg_sustain=10", 0, 127, 0.1, 2,
			[]float64{0.4, 0.6}, []float64{-4.1, -16.3}},
		{"release", "ampeg_release=0.05 ampeg_release_oncc1=2", 0, 127, 0.5, 1,
			[]float64{1.2, 1.5}, []float64{-8.7, -21.8}},
		{"delay at note on", "ampeg_delay=0.001 ampeg_delay_oncc1=1", 127, 0, 0.2, 2,
			[]float64{0.6, 1.2}, []float64{-99, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := renderSFZ(t, "<region> "+sineLoop+" "+tc.ops, 2,
				ctrl(0, 1, tc.from), noteOn(0.05, 69, 127), ctrl(tc.move, 1, tc.to), noteOff(tc.off, 69))
			full := renderSFZ(t, "<region> "+sineLoop, 0.6, noteOn(0.05, 69, 127))
			ref := powerDB(full, 0.3, 0.55)
			for i, at := range tc.at {
				got := max(windowDB(b, at)-ref, -99)
				if math.Abs(got-tc.want[i]) > 0.6 {
					t.Errorf("at %.2f s: %.1f dB, want %.1f", at, got, tc.want[i])
				}
			}
		})
	}
}

// With ampeg_dynamic=1 a decay or release under way continues from its
// current level at the rate of the new controller value, and an attack or
// hold under way plays the rest of the stage at the new time (C: matches
// the sforzando render). The levels are sforzando's, in dB re the full
// level.
func TestAmpegDynamicRunningStage(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		from, to  uint8
		move, off float64
		at        []float64
		want      []float64
	}{
		{"decay faster", "ampeg_decay=0.001 ampeg_decay_oncc1=2 ampeg_sustain=0", 127, 64, 0.4, 2.5,
			[]float64{0.6, 0.8}, []float64{-33.8, -51.8}},
		{"decay slower", "ampeg_decay=0.001 ampeg_decay_oncc1=2 ampeg_sustain=0", 64, 127, 0.4, 2.5,
			[]float64{0.6, 0.8}, []float64{-39.7, -48.8}},
		{"release faster", "ampeg_release=0.001 ampeg_release_oncc1=2", 127, 64, 1.3, 1,
			[]float64{1.5, 1.7}, []float64{-31.9, -49.8}},
		{"release slower", "ampeg_release=0.001 ampeg_release_oncc1=2", 64, 127, 1.3, 1,
			[]float64{1.5, 1.7}, []float64{-35.4, -44.5}},
		{"attack faster", "ampeg_attack=0.001 ampeg_attack_oncc1=2", 127, 64, 0.5, 3.5,
			[]float64{0.8, 1.0}, []float64{-5.6, -2.8}},
		{"attack slower", "ampeg_attack=0.001 ampeg_attack_oncc1=2", 64, 127, 0.5, 3.5,
			[]float64{0.8, 1.2}, []float64{-4.6, -2.0}},
		{"hold shorter", "ampeg_hold=0.001 ampeg_hold_oncc1=2 ampeg_decay=0.2 ampeg_sustain=10", 127, 64, 0.5, 3.5,
			[]float64{1.2, 1.5}, []float64{0, -20}},
		{"hold longer", "ampeg_hold=0.001 ampeg_hold_oncc1=2 ampeg_decay=0.2 ampeg_sustain=10", 64, 127, 0.5, 3.5,
			[]float64{1.5, 1.8}, []float64{0, -20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msgs := []timedMsg{ctrl(0, 1, tc.from), noteOn(0.05, 69, 127), noteOff(tc.off, 69), ctrl(tc.move, 1, tc.to)}
			if tc.move < tc.off {
				msgs[2], msgs[3] = msgs[3], msgs[2]
			}
			b := renderSFZ(t, "<region> "+sineLoop+" ampeg_dynamic=1 "+tc.ops, 2, msgs...)
			full := renderSFZ(t, "<region> "+sineLoop, 0.6, noteOn(0.05, 69, 127))
			ref := powerDB(full, 0.3, 0.55)
			for i, at := range tc.at {
				if got := windowDB(b, at) - ref; math.Abs(got-tc.want[i]) > 1 {
					t.Errorf("at %.2f s: %.1f dB, want %.1f", at, got, tc.want[i])
				}
			}
		})
	}
}
