package sfz

import (
	"math"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func lfoIn(i uint8) synth.ModInput { return synth.ModInput{Source: synth.ModSourceLFO, Index: i} }
func ccIn(n uint8) synth.ModInput  { return synth.ModInput{Source: synth.ModSourceCC, CC: n} }

func TestARIALFOGenerators(t *testing.T) {
	for _, tc := range []struct {
		name string
		sfz  string
		want []synth.RegionLFO
	}{
		{"all fields", "lfo01_freq=5.5 lfo01_wave=3 lfo01_delay=0.25 lfo01_fade=1.5 lfo01_phase=0.25",
			[]synth.RegionLFO{{Wave: synth.LFOSquare, Frequency: 5.5, Delay: 0.25, Fade: 1.5, Phase: 0.25}}},
		// lfoN_wave default: the sfzformat.com table lists 1 (sine) as the
		// default, but its prose says triangle is the ARIA default. This
		// library follows ARIA, so the default is the triangle (wave 0).
		{"defaults", "lfo1_freq=2", []synth.RegionLFO{{Frequency: 2}}},
		{"second LFO fills the first", "lfo02_freq=3 lfo02_wave=12",
			[]synth.RegionLFO{{}, {Wave: synth.LFOSampleHold, Frequency: 3}}},
		{"wave numbers", "lfo01_wave=7", []synth.RegionLFO{{Wave: synth.LFORampDown}}},
		// DESIGN clamps, the spec gives no limit for lfoN_freq: the
		// frequency is capped at 1000 Hz (the engine's own cap), and the
		// phase to 0..1 and the delay to 0 or more.
		{"clamped", "lfo01_freq=5000 lfo01_phase=3 lfo01_delay=-1",
			[]synth.RegionLFO{{Frequency: 1000, Phase: 1}}},
		{"no LFO opcodes", "volume=-3", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, _ := regions(t, "<region> sample=a.wav "+tc.sfz)
			if !reflect.DeepEqual(rs[0].LFOs, tc.want) {
				t.Errorf("LFOs = %+v, want %+v", rs[0].LFOs, tc.want)
			}
		})
	}
}

func TestARIALFODestinations(t *testing.T) {
	for _, tc := range []struct {
		name string
		sfz  string
		want []synth.Modulator
	}{
		{"pitch", "lfo01_pitch=50", []synth.Modulator{{Source: lfoIn(0), Dest: synth.ModDestPitch, Amount: 50}}},
		{"pitch depth by controller", "lfo01_pitch_oncc1=100",
			[]synth.Modulator{{Source: lfoIn(0), AmountSource: ccIn(1), Dest: synth.ModDestPitch, Amount: 100}}},
		{"volume is attenuation", "lfo02_volume=3",
			[]synth.Modulator{{Source: lfoIn(1), Dest: synth.ModDestAttenuation, Amount: -3}}},
		{"pan in percent", "lfo01_pan=50 lfo01_pan_oncc10=100",
			[]synth.Modulator{
				{Source: lfoIn(0), Dest: synth.ModDestPan, Amount: 0.5},
				{Source: lfoIn(0), AmountSource: ccIn(10), Dest: synth.ModDestPan, Amount: 1},
			}},
		{"cutoff and resonance", "cutoff=2000 lfo01_cutoff=1200 lfo01_resonance_oncc2=6",
			[]synth.Modulator{
				{Source: lfoIn(0), Dest: synth.ModDestFilterCutoff, Amount: 1200},
				{Source: lfoIn(0), AmountSource: ccIn(2), Dest: synth.ModDestFilterQ, Amount: 6},
			}},
		{"frequency by controller", "lfo01_freq=1 lfo01_freq_oncc112=4",
			[]synth.Modulator{{Source: ccIn(112), Dest: synth.ModDestLFOFrequency, DestIndex: 0, Amount: 4}}},
		{"frequency by LFO", "lfo03_freq_lfo01=1.3",
			[]synth.Modulator{{Source: lfoIn(0), Dest: synth.ModDestLFOFrequency, DestIndex: 2, Amount: 1.3}}},
		{"frequency by LFO and controller", "lfo03_freq_lfo02_oncc117=2",
			[]synth.Modulator{{Source: lfoIn(1), AmountSource: ccIn(117), Dest: synth.ModDestLFOFrequency, DestIndex: 2, Amount: 2}}},
		{"zero depth", "lfo01_pitch=0 lfo01_pan_oncc1=0", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav "+tc.sfz)
			if !reflect.DeepEqual(rs[0].Modulators, tc.want) {
				t.Errorf("modulators = %+v, want %+v", rs[0].Modulators, tc.want)
			}
			if len(info.Unsupported) != 0 || len(info.Approximated) != 0 {
				t.Errorf("unsupported %v approximated %v, want none", info.Unsupported, info.Approximated)
			}
		})
	}
}

// TestARIALFOAmplitude checks lfoN_amplitude against sforzando 1.982, tag
// C: matches the sforzando render, and sfizz agrees. lfo1_amplitude=50
// multiplies the gain by 0.5 times the LFO, -6.0 dB at either peak and
// silent at 0. The controller form adds percent to the depth, a modulator
// of its own.
func TestARIALFOAmplitude(t *testing.T) {
	rs, info := regions(t, "<region> sample=a.wav lfo01_amplitude=50")
	tab := rs[0].Modulators[0]
	at := func(s float64) float64 {
		i := int(math.Round((s + 1) / 2 * 127))
		return tab.Amount * (2*float64(tab.Source.Table[i]) - 1)
	}
	near(t, "attenuation at +1", at(1), 20*math.Log10(2))
	near(t, "attenuation at -1", at(-1), 20*math.Log10(2))
	if tab.Dest != synth.ModDestAttenuation || tab.Source.Source != synth.ModSourceLFO {
		t.Errorf("modulator %+v", tab)
	}
	if len(info.Approximated) != 0 {
		t.Errorf("approximated %v", info.Approximated)
	}
	rs, _ = regions(t, "<region> sample=a.wav lfo01_amplitude=50 lfo01_amplitude_oncc4=20")
	if c := rs[0].Modulators[1]; c.Source.Source != synth.ModSourceCC || c.Source.CC != 4 {
		t.Errorf("controller modulator %+v, want cc 4", c)
	} else if got := c.Amount * float64(c.Source.Table[127]); math.Abs(got-20*math.Log10(100.0/70)) > 0.01 {
		t.Errorf("at cc 127: %.3f dB, want 70 percent", got)
	}
}

func TestARIALFOUnsupported(t *testing.T) {
	rs, info := regions(t, `<region> sample=a.wav
lfo01_freq=3 lfo01_pitch=10
lfo01_phase_oncc134=1 lfo01_delay_oncc116=1 lfo01_fade_oncc1=1
lfo01_wave_oncc1=1 lfo01_cutoff=100 lfo01_pitch_smoothcc1=1
lfo17_pitch=5`)
	for _, n := range []string{
		"lfo01_phase_oncc134",
		"lfo01_wave_oncc1", "lfo01_cutoff", "lfo17_pitch",
	} {
		if info.Unsupported[n] != 1 {
			t.Errorf("%s not reported as unsupported: %v", n, info.Unsupported)
		}
	}
	for _, n := range []string{"lfo01_freq", "lfo01_pitch", "lfo01_delay_oncc116", "lfo01_fade_oncc1"} {
		if info.Unsupported[n] != 0 {
			t.Errorf("%s reported as unsupported", n)
		}
	}
	if len(rs[0].LFOs) != 1 || len(rs[0].Modulators) != 3 {
		t.Errorf("LFOs %+v modulators %+v, want one of each", rs[0].LFOs, rs[0].Modulators)
	}
	_, info = regions(t, "<region> sample=a.wav lfo01_wave=9 lfo01_pitch=10")
	if info.Unsupported["lfo01_wave"] != 1 {
		t.Errorf("wave 9 not reported: %v", info.Unsupported)
	}
}
