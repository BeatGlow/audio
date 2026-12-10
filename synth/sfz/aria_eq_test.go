package sfz

import (
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func TestARIAEQBands(t *testing.T) {
	for _, tc := range []struct {
		name string
		sfz  string
		want []synth.RegionEQ
	}{
		{"all fields", "eq1_freq=120 eq1_bw=0.5 eq1_gain=-6", []synth.RegionEQ{{Frequency: 120, Bandwidth: 0.5, Gain: -6}}},
		{"defaults of the three bands", "eq3_gain=3 eq2_gain=2 eq1_gain=1",
			[]synth.RegionEQ{{Frequency: 50, Bandwidth: 1, Gain: 1}, {Frequency: 500, Bandwidth: 1, Gain: 2}, {Frequency: 5000, Bandwidth: 1, Gain: 3}}},
		{"third band fills the first", "eq3_freq=9000", []synth.RegionEQ{{Frequency: 50, Bandwidth: 1}, {Frequency: 500, Bandwidth: 1}, {Frequency: 9000, Bandwidth: 1}}},
		{"clamped to the ranges", "eq1_freq=99999 eq1_bw=100 eq1_gain=-200", []synth.RegionEQ{{Frequency: 30000, Bandwidth: 4, Gain: -96}}},
		{"clamped low", "eq1_bw=0 eq1_gain=100", []synth.RegionEQ{{Frequency: 50, Bandwidth: 0.001, Gain: 24}}},
		// DESIGN, spec silent (it defines three bands): bands 4 and up
		// default to 5000 Hz, like the third.
		{"beyond three", "eq5_gain=1", []synth.RegionEQ{{Frequency: 50, Bandwidth: 1}, {Frequency: 500, Bandwidth: 1}, {Frequency: 5000, Bandwidth: 1}, {Frequency: 5000, Bandwidth: 1}, {Frequency: 5000, Bandwidth: 1, Gain: 1}}},
		{"no EQ opcodes", "volume=-3", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav "+tc.sfz)
			if !reflect.DeepEqual(rs[0].EQ, tc.want) {
				t.Errorf("EQ = %+v, want %+v", rs[0].EQ, tc.want)
			}
			if len(info.Unsupported) != 0 {
				t.Errorf("unsupported %v", info.Unsupported)
			}
		})
	}
}

func TestARIAEQModulators(t *testing.T) {
	vel := synth.ModInput{Source: synth.ModSourceVelocity}
	for _, tc := range []struct {
		name string
		sfz  string
		want []synth.Modulator
	}{
		{"controller forms", "eq1_freq_oncc1=100 eq1_bw_oncc2=0.5 eq1_gain_oncc3=6",
			[]synth.Modulator{
				{Source: ccIn(1), Dest: synth.ModDestEQFrequency, Amount: 100},
				{Source: ccIn(2), Dest: synth.ModDestEQBandwidth, Amount: 0.5},
				{Source: ccIn(3), Dest: synth.ModDestEQGain, Amount: 6},
			}},
		{"band index", "eq2_gain_oncc3=6", []synth.Modulator{{Source: ccIn(3), Dest: synth.ModDestEQGain, DestIndex: 1, Amount: 6}}},
		{"velocity", "eq1_vel2freq=1000 eq1_vel2gain=-4",
			[]synth.Modulator{
				{Source: vel, Dest: synth.ModDestEQFrequency, Amount: 1000},
				{Source: vel, Dest: synth.ModDestEQGain, Amount: -4},
			}},
		{"lfo", "lfo1_freq=2 lfo1_eq2gain=6 lfo1_eq1freq_oncc4=300",
			[]synth.Modulator{
				{Source: lfoIn(0), Dest: synth.ModDestEQFrequency, Amount: 300, AmountSource: ccIn(4)},
				{Source: lfoIn(0), Dest: synth.ModDestEQGain, DestIndex: 1, Amount: 6},
			}},
		{"envelope", "eg1_time1=1 eg1_level1=1 eg1_eq1bw=2 eg1_eq1gain_oncc5=3",
			[]synth.Modulator{
				{Source: synth.ModInput{Source: synth.ModSourceEnvelope}, Dest: synth.ModDestEQBandwidth, Amount: 2},
				{Source: synth.ModInput{Source: synth.ModSourceEnvelope}, AmountSource: ccIn(5), Dest: synth.ModDestEQGain, Amount: 3},
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav "+tc.sfz)
			if !reflect.DeepEqual(rs[0].Modulators, tc.want) {
				t.Errorf("modulators = %+v, want %+v", rs[0].Modulators, tc.want)
			}
			if len(info.Unsupported) != 0 {
				t.Errorf("unsupported %v", info.Unsupported)
			}
		})
	}
}

func TestARIAEQUnsupported(t *testing.T) {
	_, info := regions(t, "<region> sample=a.wav eq1_gain=3 eq1_type=lshelf eq9_gain=3 lfo1_freq=1 lfo1_eq9freq=5")
	for _, n := range []string{"eq1_type", "eq9_gain", "lfo1_eq9freq"} {
		if info.Unsupported[n] != 1 {
			t.Errorf("%s not reported: %v", n, info.Unsupported)
		}
	}
	if info.Unsupported["eq1_gain"] != 0 {
		t.Errorf("eq1_gain reported: %v", info.Unsupported)
	}
}
