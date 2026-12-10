package sfz

import (
	"math"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func TestFilterTypes(t *testing.T) {
	for _, tc := range []struct {
		typ         string
		want        synth.FilterType
		approx, uns bool
	}{
		{"", synth.FilterLowpass, false, false},
		{"lpf_2p", synth.FilterLowpass, false, false},
		{"hpf_2p", synth.FilterHighpass, false, false},
		{"bpf_2p", synth.FilterBandpass, false, false},
		{"brf_2p", synth.FilterNotch, false, false},
		{"lpf_1p", synth.FilterLowpass1, false, false},
		{"hpf_1p", synth.FilterHighpass1, false, false},
		{"HPF_2P_SV", synth.FilterHighpass, true, false},
		{"bpf_1p", synth.FilterBandpass, true, false},
		{"hpf_4p", synth.FilterHighpass, false, false},
		{"lpf_6p", synth.FilterLowpass, true, false},
		{"comb", synth.FilterLowpass, false, true},
		{"pink", synth.FilterLowpass, false, true},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav cutoff=1000 fil_type="+tc.typ)
			wantCut := 1000.0
			if tc.uns {
				wantCut = 0
			}
			if rs[0].FilterType != tc.want || rs[0].FilterCutoff != wantCut {
				t.Errorf("type %v cutoff %v, want %v and %v", rs[0].FilterType, rs[0].FilterCutoff, tc.want, wantCut)
			}
			if got := len(info.Approximated) > 0; got != tc.approx {
				t.Errorf("approximated = %v", info.Approximated)
			}
			if got := len(info.Unsupported) > 0; got != tc.uns {
				t.Errorf("unsupported = %v", info.Unsupported)
			}
		})
	}
}

func TestSecondFilter(t *testing.T) {
	rs, info := regions(t, `<region> sample=a.wav cutoff=1000 fil2_type=hpf_2p cutoff2=300 resonance2=6
fil2_veltrack=1200 cutoff2_oncc74=2400 resonance2_oncc1=12 fil2_keytrack=100 fil2_keycenter=60`)
	r := rs[0]
	if want := (synth.RegionFilter{Type: synth.FilterHighpass, Cutoff: 300, Q: 6}); r.Filter2 != want {
		t.Errorf("Filter2 = %+v, want %+v", r.Filter2, want)
	}
	got := map[synth.ModDest][]float64{}
	for _, m := range r.Modulators {
		got[m.Dest] = append(got[m.Dest], m.Amount)
	}
	if !reflect.DeepEqual(got[synth.ModDestFilter2Q], []float64{12}) {
		t.Errorf("Q modulators = %v", got[synth.ModDestFilter2Q])
	}
	if len(got[synth.ModDestFilter2Cutoff]) != 3 {
		t.Errorf("cutoff modulators = %v, want velocity, key and controller", got[synth.ModDestFilter2Cutoff])
	}
	// sfzformat.com fil_veltrack: cents of cutoff change at full velocity,
	// and cutoff_ccN: cents of cutoff at full controller; the fil2 forms
	// follow them. So velocity 1200 gives 1200 cents at velocity 127 and
	// the controller 2400 cents at CC 74 = 127 (not 12 or 2.4 octaves
	// misread as other units).
	if m := find(t, r, synth.ModDestFilter2Cutoff, synth.ModSourceVelocity, 0); m.Amount != 1200 || len(m.Source.Table) != 0 {
		t.Errorf("fil2_veltrack modulator %+v, want a linear 1200 cents", m)
	}
	if m := find(t, r, synth.ModDestFilter2Cutoff, synth.ModSourceCC, 74); m.Amount != 2400 || len(m.Source.Table) != 0 {
		t.Errorf("cutoff2_oncc74 modulator %+v, want a linear 2400 cents", m)
	}
	// fil_keytrack: cents per key from fil_keycenter: 100 cents per key
	// above key 60, so key 72 is +1200 and key 48 is -1200.
	km := find(t, r, synth.ModDestFilter2Cutoff, synth.ModSourceKey, 0)
	cents := func(k int) float64 {
		x := float64(km.Source.Table[k])
		if km.Source.Bipolar {
			x = 2*x - 1
		}
		return km.Amount * x
	}
	if math.Abs(cents(72)-1200) > 1 || math.Abs(cents(48)+1200) > 1 || math.Abs(cents(60)) > 1 {
		t.Errorf("key tracking at keys 72, 48, 60 = %.1f, %.1f, %.1f cents, want 1200, -1200, 0", cents(72), cents(48), cents(60))
	}
	if len(info.Unsupported) != 0 {
		t.Errorf("unsupported = %v", info.Unsupported)
	}
}

func TestSecondFilterOff(t *testing.T) {
	// Without a cutoff2 the second filter does not exist, and its
	// modulators, and those of other opcodes aimed at it, are not read.
	rs, info := regions(t, `<region> sample=a.wav cutoff=1000 fil2_type=hpf_2p cutoff2_oncc74=2400 lfo01_cutoff2=100 lfo01_freq=3`)
	if rs[0].Filter2.Cutoff != 0 || len(rs[0].Modulators) != 0 {
		t.Errorf("Filter2 %+v modulators %v", rs[0].Filter2, rs[0].Modulators)
	}
	if info.Unsupported["cutoff2_oncc74"] != 1 || info.Unsupported["lfo01_cutoff2"] != 1 {
		t.Errorf("unsupported = %v", info.Unsupported)
	}
	_, info = regions(t, `<region> sample=a.wav cutoff2=300 fil2_type=comb`)
	if info.Unsupported["fil2_type=comb"] != 1 {
		t.Errorf("unsupported = %v", info.Unsupported)
	}
}

func TestSecondFilterGenerators(t *testing.T) {
	rs, _ := regions(t, `<region> sample=a.wav cutoff2=300 lfo01_freq=4 lfo01_cutoff2=1200 lfo01_resonance2_oncc1=6
eg01_time1=1 eg01_level1=1 eg01_cutoff2=2400 eg01_resonance2_oncc2=3`)
	want := []synth.Modulator{
		{Source: synth.ModInput{Source: synth.ModSourceEnvelope}, Dest: synth.ModDestFilter2Cutoff, Amount: 2400},
		{Source: synth.ModInput{Source: synth.ModSourceEnvelope}, AmountSource: ccIn(2), Dest: synth.ModDestFilter2Q, Amount: 3},
		{Source: lfoIn(0), Dest: synth.ModDestFilter2Cutoff, Amount: 1200},
		{Source: lfoIn(0), AmountSource: ccIn(1), Dest: synth.ModDestFilter2Q, Amount: 6},
	}
	if !reflect.DeepEqual(rs[0].Modulators, want) {
		t.Errorf("modulators = %+v, want %+v", rs[0].Modulators, want)
	}
}

func TestARIAVariables(t *testing.T) {
	vel := synth.ModInput{Source: synth.ModSourceVelocity}
	for _, tc := range []struct {
		name string
		sfz  string
		want []synth.Modulator
		appr bool
	}{
		{"velocity times controller", "cutoff=500 var01_cutoff=6000 var01_mod=mult var01_oncc131=1 var01_oncc111=1",
			[]synth.Modulator{{Source: ccIn(111), AmountSource: vel, Dest: synth.ModDestFilterCutoff, Amount: 6000}}, false},
		{"add is the default", "var01_pitch=100 var01_oncc1=1 var01_oncc2=0.5",
			[]synth.Modulator{
				{Source: ccIn(1), Dest: synth.ModDestPitch, Amount: 100},
				{Source: ccIn(2), Dest: synth.ModDestPitch, Amount: 50},
			}, false},
		{"mult values multiply", "var02_volume=6 var02_mod=mult var02_oncc1=0.5 var02_oncc2=0.5",
			[]synth.Modulator{{Source: ccIn(1), AmountSource: ccIn(2), Dest: synth.ModDestAttenuation, Amount: -1.5}}, false},
		{"one input", "var01_pan=100 var01_mod=mult var01_oncc10=1",
			[]synth.Modulator{{Source: ccIn(10), Dest: synth.ModDestPan, Amount: 1}}, false},
		{"three inputs drop the third", "var01_pitch=10 var01_mod=mult var01_oncc1=1 var01_oncc2=1 var01_oncc3=1",
			[]synth.Modulator{{Source: ccIn(1), AmountSource: ccIn(2), Dest: synth.ModDestPitch, Amount: 10}}, true},
		{"two targets", "var01_pitch=10 var01_volume=2 var01_oncc1=1",
			[]synth.Modulator{
				{Source: ccIn(1), Dest: synth.ModDestPitch, Amount: 10},
				{Source: ccIn(1), Dest: synth.ModDestAttenuation, Amount: -2},
			}, false},
		{"no filter, no cutoff", "var01_cutoff=100 var01_oncc1=1", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs, info := regions(t, "<region> sample=a.wav "+tc.sfz)
			if !reflect.DeepEqual(rs[0].Modulators, tc.want) {
				t.Errorf("modulators = %+v, want %+v", rs[0].Modulators, tc.want)
			}
			if got := info.Approximated["varNN_mod=mult>2"] > 0; got != tc.appr {
				t.Errorf("approximated = %v", info.Approximated)
			}
			for k := range info.Unsupported {
				if tc.name != "no filter, no cutoff" {
					t.Errorf("unsupported %s", k)
				}
			}
		})
	}
}
