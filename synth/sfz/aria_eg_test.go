package sfz

import (
	"fmt"
	"math"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func TestFlexEnvelopeLoad(t *testing.T) {
	rs, info := regions(t, `<region> sample=a.wav
eg01_time1=0.5 eg01_level1=1 eg01_shape1=-2 eg01_time2=1 eg01_level2=0.25
eg01_sustain=1 eg01_pitch=300 eg01_pan=50 eg01_volume=-6
eg01_pitch_oncc20=100 eg01_time2_oncc30=2
eg02_ampeg=1 eg02_time1=0.1 eg02_level1=1 eg02_time2=0.4 eg02_level2=0 eg02_sustain=1 eg02_dynamic=1`)
	r := rs[0]
	want := []synth.RegionEnvelope{
		{Points: []synth.EnvelopeSegment{{}, {Time: 0.5, Level: 1, Shape: -2}, {Time: 1, Level: 0.25}}, Sustain: 1},
		{Points: []synth.EnvelopeSegment{{}, {Time: 0.1, Level: 1}, {Time: 0.4}}, Sustain: 1, Amplitude: true},
	}
	if !reflect.DeepEqual(r.Envelopes, want) {
		t.Fatalf("envelopes\n got %+v\nwant %+v", r.Envelopes, want)
	}
	type dm struct {
		dest   synth.ModDest
		amount float64
		amtSrc synth.ModSource
	}
	var got []dm
	for _, m := range r.Modulators {
		if m.Source.Source == synth.ModSourceEnvelope && m.Source.Index == 0 {
			got = append(got, dm{m.Dest, m.Amount, m.AmountSource.Source})
		}
	}
	wantMods := []dm{
		{synth.ModDestPitch, 300, synth.ModSourceNone},
		{synth.ModDestPitch, 100, synth.ModSourceCC},
		{synth.ModDestAttenuation, 6, synth.ModSourceNone},
		{synth.ModDestPan, 0.5, synth.ModSourceNone},
	}
	if !reflect.DeepEqual(got, wantMods) {
		t.Errorf("modulators of eg01\n got %+v\nwant %+v", got, wantMods)
	}
	if info.Unsupported["eg02_dynamic"] != 1 {
		t.Errorf("Unsupported[eg02_dynamic] = %d, want 1 (counts %v)", info.Unsupported["eg02_dynamic"], info.Unsupported)
	}
	for k := range info.Unsupported {
		if k != "eg02_dynamic" {
			t.Errorf("unexpected unsupported opcode %s", k)
		}
	}
}

func TestFlexEnvelopeDestinations(t *testing.T) {
	for _, tc := range []struct {
		name, ops string
		mods      int
		dest      synth.ModDest
		unread    string
	}{
		{"cutoff with a filter", "cutoff=1000 eg01_cutoff=2400", 1, synth.ModDestFilterCutoff, ""},
		{"cutoff without a filter is reported", "eg01_cutoff=2400", 0, 0, "eg01_cutoff"},
		{"resonance with a filter", "cutoff=1000 eg01_resonance=6", 1, synth.ModDestFilterQ, ""},
		{"amplitude", "eg01_amplitude=50", 1, synth.ModDestAttenuation, ""},
		{"eq frequency", "eg01_eq1freq=100", 1, synth.ModDestEQFrequency, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, `<region> sample=a.wav `+tc.ops+` eg01_time1=1 eg01_level1=1`)
			r := rs[0]
			if len(r.Modulators) != tc.mods {
				t.Fatalf("%d modulators, want %d: %+v", len(r.Modulators), tc.mods, r.Modulators)
			}
			if tc.mods > 0 && r.Modulators[0].Dest != tc.dest {
				t.Errorf("dest %d, want %d", r.Modulators[0].Dest, tc.dest)
			}
			if (len(r.Envelopes) == 1) != (tc.mods > 0) {
				t.Errorf("%d envelopes for %d modulators", len(r.Envelopes), tc.mods)
			}
			if tc.unread != "" && info.Unsupported[tc.unread] != 1 {
				t.Errorf("Unsupported = %v, want %s counted", info.Unsupported, tc.unread)
			}
		})
	}
}

// TestFlexEnvelopeAmplitudeTable checks egN_amplitude against sforzando
// 1.982, tag C: matches the sforzando render, and sfizz agrees.
// eg1_amplitude=50 over a rise from level 0 to 1 in 1 s plays 0.5 times the
// level (-6.01 dB at level 1, -12.04 at level 0.5), eg1_amplitude=100 the
// level itself (-6.02 at 0.5).
func TestFlexEnvelopeAmplitudeTable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		a     float64
		index int     // table index; level L = 2*index/127 - 1.
		want  float64 // dB.
	}{
		{"a50 level 1", 50, 127, 6.02},
		{"a50 level 0.5", 50, 95, 12.10}, // L = 0.496.
		{"a100 level 0.5", 100, 95, 6.09},
		{"a100 level 1", 100, 127, 0},
		// Below 0 no reference renders a level; it stays silent (tag U).
		{"a100 level -0.0079", 100, 63, 144},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, _ := regions(t, fmt.Sprintf(`<region> sample=a.wav eg01_amplitude=%g eg01_time1=1 eg01_level1=1`, tc.a))
			m := rs[0].Modulators[0]
			got := m.Amount * (2*float64(m.Source.Table[tc.index]) - 1)
			if math.Abs(got-tc.want) > 0.02 {
				t.Errorf("attenuation = %.4f dB, want %.4f", got, tc.want)
			}
		})
	}
}

// TestFlexEnvelopeAmplitudeController checks the controller form: like
// other SFZ _onccN forms it adds percent to egN_amplitude, and the gain is
// that sum times the level (the product measured above), so the
// controller is a modulator of its own: 50 percent at CC 127 is 6.02 dB
// and 0 silent.
func TestFlexEnvelopeAmplitudeController(t *testing.T) {
	rs, info := regions(t, `<region> sample=a.wav eg01_amplitude_oncc1=50 eg01_time1=1 eg01_level1=1`)
	if len(rs[0].Modulators) != 2 {
		t.Fatalf("modulators %+v, want the level and the controller", rs[0].Modulators)
	}
	m := rs[0].Modulators[1]
	if m.Source.Source != synth.ModSourceCC || m.Source.CC != 1 {
		t.Fatalf("source %+v, want CC 1", m.Source)
	}
	at := func(i int) float64 { return m.Amount * float64(m.Source.Table[i]) }
	if got := at(127); math.Abs(got-6.02) > 0.01 {
		t.Errorf("at CC 127 = %.4f dB, want 6.02", got)
	}
	if got := at(0); got < 140 {
		t.Errorf("at CC 0 = %.4f dB, want silence", got)
	}
	if len(info.Approximated) != 0 {
		t.Errorf("Approximated = %v", info.Approximated)
	}
}

// TestFlexEnvelopeDefaultSustain checks an egN without egN_sustain against
// sforzando 1.982, tag C: matches the sforzando render, and sfizz agrees.
// It sustains at point 0 and runs from there after the note off.
func TestFlexEnvelopeDefaultSustain(t *testing.T) {
	b := renderSFZ(t, "<region> "+sineLoop+" ampeg_release=2 eg1_time1=0.5 eg1_level1=1 eg1_time2=0.5 eg1_level2=0 eg1_pitch=1200",
		1, noteOn(0, 69, 127), noteOff(0.5, 69))
	for at, want := range map[float64]float64{0.25: 0, 0.45: 0, 0.6: 247.1, 0.75: 606.6, 0.9: 967.2} {
		if got := centsAt(b, at-0.01, at+0.01); math.Abs(got-want) > 20 {
			t.Errorf("pitch at %.2f s: %.1f cents, sforzando %.1f", at, got, want)
		}
	}
	b = renderSFZ(t, "<region> "+sineLoop+" eg1_ampeg=1 eg1_time1=0.1 eg1_level1=1 eg1_time2=0.5 eg1_level2=0.5 eg1_time3=0.5 eg1_level3=0",
		1.3, noteOn(0, 69, 127), noteOff(1, 69))
	if got := powerDB(b, 0.05, 0.95); got > -100 {
		t.Errorf("amplitude egN while held: %.1f dB, sforzando silent", got)
	}
	if got := powerDB(b, 1.1, 1.2); got < -30 {
		t.Errorf("amplitude egN after the note off: %.1f dB, sforzando plays", got)
	}
}
