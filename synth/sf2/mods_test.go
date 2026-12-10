package sf2

import (
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

const (
	srcCC74    = 0x0080 | 74
	srcCC1     = 0x0081
	srcVelNeg  = 0x0502 // default velocity source: concave, negative.
	srcVelLin  = 0x0002
	srcCC7Bad  = 0x0080 | 6
	srcLinkSrc = 0x007f
)

func ccIn(cc uint8) synth.ModInput { return synth.ModInput{Source: synth.ModSourceCC, CC: cc} }

// modBank has one instrument zone and one preset zone with the given
// modulators.
func modBank(imods, pmods []tMod) tBank {
	bk := simpleBank(nil)
	if imods != nil {
		bk.insts[0].mods = [][]tMod{imods}
	}
	if pmods != nil {
		bk.presets[0].mods = [][]tMod{pmods}
	}
	return bk
}

func TestModulatorConversion(t *testing.T) {
	tests := []struct {
		name      string
		imods     []tMod
		pmods     []tMod
		want      []synth.Modulator
		noDefVel  bool
		unsupport int
		kinds     map[string]int
	}{
		{
			name:  "cc74 to filter cutoff",
			imods: []tMod{{src: srcCC74, dest: genInitialFilterFc, amount: -2400}},
			want:  []synth.Modulator{{Source: ccIn(74), Dest: synth.ModDestFilterCutoff, Amount: -2400}},
		},
		{
			name:  "units follow the generators",
			imods: []tMod{{src: srcCC74, dest: genInitialAttenuation, amount: 100}, {src: srcCC74, dest: genPan, amount: 250}, {src: srcCC74, dest: genSustainModEnv, amount: 500}, {src: srcCC74, dest: genCoarseTune, amount: 2}},
			want: []synth.Modulator{
				{Source: ccIn(74), Dest: synth.ModDestAttenuation, Amount: 100 * 0.1},
				{Source: ccIn(74), Dest: synth.ModDestPan, Amount: 0.5},
				{Source: ccIn(74), Dest: synth.ModDestModSustain, Amount: -0.5},
				{Source: ccIn(74), Dest: synth.ModDestPitch, Amount: 200},
			},
		},
		{
			name: "local replaces global",
			// Set in the test body: the global zone has the same modulator.
		},
		{
			name:  "preset adds to instrument",
			imods: []tMod{{src: srcCC74, dest: genInitialFilterFc, amount: -1000}},
			pmods: []tMod{{src: srcCC74, dest: genInitialFilterFc, amount: -500}},
			want: []synth.Modulator{
				{Source: ccIn(74), Dest: synth.ModDestFilterCutoff, Amount: -1000},
				{Source: ccIn(74), Dest: synth.ModDestFilterCutoff, Amount: -500},
			},
		},
		{
			name:  "default override is the difference",
			imods: []tMod{{src: srcCC1, dest: genVibLfoToPitch, amount: 150}},
			want:  []synth.Modulator{{Source: ccIn(1), Dest: synth.ModDestVibLFOToPitch, Amount: 100}},
		},
		{
			name:  "default velocity to attenuation off",
			imods: []tMod{{src: srcVelNeg, dest: genInitialAttenuation, amount: 0}},
			want:  nil, noDefVel: true,
		},
		{
			name:  "default velocity to attenuation changed",
			imods: []tMod{{src: srcVelNeg, dest: genInitialAttenuation, amount: 480}},
			want: []synth.Modulator{{
				Source: synth.ModInput{Source: synth.ModSourceVelocity, Curve: synth.ModCurveConcave, Negative: true},
				Dest:   synth.ModDestAttenuation, Amount: -480 * 0.1,
			}},
		},
		{
			name:  "default velocity with another curve is not the default",
			imods: []tMod{{src: srcVelLin, dest: genInitialAttenuation, amount: 0}, {src: srcVelLin, dest: genInitialAttenuation, amount: 200}},
			want:  []synth.Modulator{{Source: synth.ModInput{Source: synth.ModSourceVelocity}, Dest: synth.ModDestAttenuation, Amount: 20}},
		},
		{
			name:  "preset on a default adds its amount",
			pmods: []tMod{{src: srcCC1, dest: genVibLfoToPitch, amount: 25}},
			want:  []synth.Modulator{{Source: ccIn(1), Dest: synth.ModDestVibLFOToPitch, Amount: 25}},
		},
		{
			name: "unsupported records are skipped",
			imods: []tMod{
				{src: srcCC74, dest: genInitialFilterFc | 0x8000, amount: 10},  // link.
				{src: srcCC7Bad, dest: genInitialFilterFc, amount: 10},         // forbidden controller.
				{src: srcLinkSrc, dest: genInitialFilterFc, amount: 10},        // link source.
				{src: srcCC74, dest: genInitialFilterFc, amount: 10, trans: 2}, // absolute value.
				{src: srcCC74, dest: genDelayModLFO, amount: 10},               // no destination.
				{src: srcCC74, dest: genPan, amount: 10, amtSrc: 0x0080 | 120}, // forbidden amount source.
				{src: 0x0400*7 | 2, dest: genPan, amount: 10},                  // reserved curve type 7.
				{src: srcCC74, dest: genPan, amount: 100, amtSrc: 0x0002},      // applied.
			},
			want:      []synth.Modulator{{Source: ccIn(74), AmountSource: synth.ModInput{Source: synth.ModSourceVelocity}, Dest: synth.ModDestPan, Amount: 0.2}},
			unsupport: 7,
			kinds: map[string]int{
				"linked modulator": 1, "unsupported source": 3, "absolute value transform": 1,
				"destination delayModLFO": 1, "unsupported amount source": 1,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bk := modBank(tc.imods, tc.pmods)
			if tc.name == "local replaces global" {
				bk.insts[0].zones = [][]tGen{nil, {sample(0)}}
				bk.insts[0].mods = [][]tMod{
					{{src: srcCC74, dest: genInitialFilterFc, amount: -1000}, {src: srcCC74, dest: genPan, amount: 500}},
					{{src: srcCC74, dest: genInitialFilterFc, amount: -3000}},
				}
				tc.want = []synth.Modulator{
					{Source: ccIn(74), Dest: synth.ModDestFilterCutoff, Amount: -3000},
					{Source: ccIn(74), Dest: synth.ModDestPan, Amount: 1},
				}
			}
			wt, info := mustLoad(t, bk)
			rs := wt.Presets[0].Regions
			if len(rs) != 1 {
				t.Fatalf("%d regions", len(rs))
			}
			if !reflect.DeepEqual(rs[0].Modulators, tc.want) {
				t.Errorf("modulators\n got %+v\nwant %+v", rs[0].Modulators, tc.want)
			}
			if rs[0].NoDefaultVelocity != tc.noDefVel {
				t.Errorf("NoDefaultVelocity = %v", rs[0].NoDefaultVelocity)
			}
			if info.UnsupportedModulators != tc.unsupport {
				t.Errorf("unsupported %d, want %d (%v)", info.UnsupportedModulators, tc.unsupport, info.UnsupportedModulatorKinds)
			}
			if info.AppliedModulators+info.UnsupportedModulators != info.Modulators {
				t.Errorf("counts %d + %d != %d", info.AppliedModulators, info.UnsupportedModulators, info.Modulators)
			}
			if tc.kinds != nil && !reflect.DeepEqual(info.UnsupportedModulatorKinds, tc.kinds) {
				t.Errorf("kinds %v, want %v", info.UnsupportedModulatorKinds, tc.kinds)
			}
		})
	}
}
