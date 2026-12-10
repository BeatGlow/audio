package sfz

import (
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func TestExtendedControllerSources(t *testing.T) {
	for _, tc := range []struct {
		cc   string
		want synth.ModSource
	}{
		{"135", synth.ModSourceRandom},
		{"136", synth.ModSourceRandomBipolar},
		{"137", synth.ModSourceAlternate},
		{"140", synth.ModSourceKeyDelta},
		{"141", synth.ModSourceKeyDeltaAbs},
	} {
		t.Run(tc.cc, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav pitch_oncc"+tc.cc+"=100")
			if len(info.Unsupported) != 0 {
				t.Errorf("unsupported %v", info.Unsupported)
			}
			var got []synth.Modulator
			for _, m := range rs[0].Modulators {
				if m.Dest == synth.ModDestPitch {
					got = append(got, m)
				}
			}
			if len(got) != 1 || got[0].Source.Source != tc.want || got[0].Amount != 100 {
				t.Errorf("modulators %+v, want one of %v with amount 100", got, tc.want)
			}
		})
	}
}

func TestControllersWithoutSource(t *testing.T) {
	for _, cc := range []string{"132", "134", "138", "142"} {
		_, info := regions(t, "<region> sample=a.wav pitch_oncc"+cc+"=100")
		if info.Unsupported["pitch_oncc"+cc] != 1 {
			t.Errorf("cc %s: unsupported %v, want pitch_oncc%s reported", cc, info.Unsupported, cc)
		}
	}
}

func TestKeyDeltaOnlyWhereItIsNotNormalized(t *testing.T) {
	// Opcodes that map the controller through a 0 to 127 table cannot take
	// a semitone distance: they stay reported. The linear ones read it.
	_, info := regions(t, `<region> sample=a.wav amplitude_oncc140=50 xfin_locc140=0 xfin_hicc140=10 pitch_oncc140=100 pitch_curvecc140=1`)
	for _, name := range []string{"amplitude_oncc140", "xfin_locc140", "xfin_hicc140"} {
		if info.Unsupported[name] != 1 {
			t.Errorf("%s: unsupported %v, want it reported", name, info.Unsupported)
		}
	}
	if info.Unsupported["pitch_oncc140"] != 0 {
		t.Errorf("pitch_oncc140 reported: %v", info.Unsupported)
	}
}

func TestBearSaxPortamentoEnvelope(t *testing.T) {
	// The only destination of eg06 is the key delta pitch, which keeps the
	// envelope and its controller times.
	rs, info := regions(t, `<region> sample=a.wav
eg06_time1=0.1 eg06_level1=0 eg06_time0=0 eg06_level0=1 eg06_pitch_oncc140=100
eg06_time1_oncc120=0.5 eg06_time1_oncc123=-0.2
lfo01_freq=5 lfo01_pitch=10 lfo01_phase_oncc135=1`)
	if len(info.Unsupported) != 0 {
		t.Errorf("unsupported %v", info.Unsupported)
	}
	r := rs[0]
	if len(r.Envelopes) != 1 {
		t.Fatalf("envelopes %+v", r.Envelopes)
	}
	var pitch, time120, time123, phase int
	for _, m := range r.Modulators {
		switch {
		case m.Dest == synth.ModDestPitch && m.Source.Source == synth.ModSourceEnvelope && m.AmountSource.Source == synth.ModSourceKeyDelta:
			pitch++
		case m.Dest == synth.ModDestEnvelopeTime && m.Source.CC == 120 && m.Amount == 0.5:
			time120++
		case m.Dest == synth.ModDestEnvelopeTime && m.Source.CC == 123 && m.Amount == -0.2:
			time123++
		case m.Dest == synth.ModDestLFOPhase && m.Source.Source == synth.ModSourceRandom:
			phase++
		}
	}
	if pitch != 1 || time120 != 1 || time123 != 1 || phase != 1 {
		t.Errorf("pitch %d, time cc120 %d, time cc123 %d, phase %d, want one each: %+v", pitch, time120, time123, phase, r.Modulators)
	}
}
