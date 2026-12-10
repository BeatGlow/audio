package sfz

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

func TestMinimalRegion(t *testing.T) {
	wt, info := load(t, files("<region> sample=a.wav"), LoadOptions{})
	if len(wt.Presets) != 1 || wt.Presets[0].Bank != 0 || wt.Presets[0].Program != 0 || wt.Presets[0].Name != "main" {
		t.Fatalf("preset: %+v", wt.Presets)
	}
	if info.Files != 1 || info.Regions != 1 || info.Samples != 1 || info.SampleFrames != 100 {
		t.Errorf("info: %+v", info)
	}
	s := wt.Samples[0]
	if s.Name != "a.wav" || s.RateHz != 8000 || len(s.Data) != 100 || s.Data[50] != 50.0/32768 {
		t.Errorf("sample: %q %d %d", s.Name, s.RateHz, len(s.Data))
	}
	got := wt.Presets[0].Regions[0]
	want := synth.Region{
		KeyHi: 127, VelHi: 127, RootKey: 60, ScaleTuning: 100, FixedKey: -1, FixedVelocity: -1, End: 100, NoDefaultVelocityFilter: true, NoDefaultExpression: true, NoDefaultModWheel: true, FullScaleInputs: true,
		VolumeEnvelope: synth.DAHDSR{Sustain: 0}, VolumeCurve: synth.VolumeCurveARIA, FilterResonance: synth.FilterResonanceSFZ, Boost: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("region:\n got %+v\nwant %+v", got, want)
	}
	if len(info.Unsupported) != 0 || len(info.Invalid) != 0 {
		t.Errorf("reports: %v %v", info.Unsupported, info.Invalid)
	}
}

func TestHeaderInheritance(t *testing.T) {
	rs, _ := regions(t, `
<global> lovel=10 volume=-6 pan=50
<master> pan=-20 transpose=2
<group> hikey=70 volume=-3
<region> sample=a.wav lokey=60 volume=-1
<region> sample=b.wav lokey=65
<group> lokey=30
<region> sample=a.wav
<global> hivel=99
<region> sample=a.wav
`)
	if len(rs) != 4 {
		t.Fatalf("%d regions", len(rs))
	}
	// Region 0: own volume, group hikey, master pan and transpose, global lovel.
	r := rs[0]
	if r.KeyLo != 60 || r.KeyHi != 70 || r.VelLo != 10 || r.VelHi != 127 {
		t.Errorf("ranges: %+v", r)
	}
	near(t, "attenuation", r.Attenuation, 1)
	near(t, "pan", r.Pan, -0.2)
	near(t, "tune", r.Tune, 200)
	// Region 1 takes the group volume.
	near(t, "attenuation 1", rs[1].Attenuation, 3)
	// A new group resets the group level, not the master or global ones.
	if rs[2].KeyLo != 30 || rs[2].KeyHi != 127 {
		t.Errorf("second group range %d..%d", rs[2].KeyLo, rs[2].KeyHi)
	}
	near(t, "attenuation 2", rs[2].Attenuation, 6)
	// A new global resets everything below it.
	r = rs[3]
	if r.VelLo != 0 || r.VelHi != 99 || r.Attenuation != 0 || r.Pan != 0 || r.Tune != 0 {
		t.Errorf("after the second global: %+v", r)
	}
}

func TestDefineAndComments(t *testing.T) {
	rs, _ := regions(t, `
// a comment
#define $KEY 62
#define $FILE a.wav // trailing comment
/* a block
   comment <region> sample=b.wav */
<region> sample=$FILE key=$KEY
<region> sample=$FILE lokey=$KEY hikey=$KEY // c
`)
	if len(rs) != 2 {
		t.Fatalf("%d regions", len(rs))
	}
	for _, r := range rs {
		if r.KeyLo != 62 || r.KeyHi != 62 {
			t.Errorf("range %d..%d", r.KeyLo, r.KeyHi)
		}
	}
	if rs[0].RootKey != 62 {
		t.Errorf("root %d", rs[0].RootKey)
	}
}

func TestInclude(t *testing.T) {
	fsys := files(`
#define $VOL -12
#include "inc/one.sfz"
<region> sample=b.wav
`)
	fsys["inc/one.sfz"] = &fstest.MapFile{Data: []byte("<group> volume=$VOL\n<region> sample=a.wav\n#include \"two.sfz\"\n")}
	fsys["inc/two.sfz"] = &fstest.MapFile{Data: []byte("<region> sample=b.wav key=c5\n")}
	wt, info := load(t, fsys, LoadOptions{})
	rs := wt.Presets[0].Regions
	if info.Files != 3 || len(rs) != 3 {
		t.Fatalf("files %d regions %d", info.Files, len(rs))
	}
	// Samples are relative to the main file, not the include.
	if wt.Samples[rs[0].Sample].Name != "a.wav" {
		t.Errorf("sample %q", wt.Samples[rs[0].Sample].Name)
	}
	near(t, "included volume", rs[0].Attenuation, 12)
	if rs[1].KeyLo != 72 {
		t.Errorf("key of the nested include: %d", rs[1].KeyLo)
	}
	// The group stays in force after the include, and the last region keeps it.
	near(t, "after the include", rs[2].Attenuation, 12)
}

func TestIncludeErrors(t *testing.T) {
	cases := map[string]func(fstest.MapFS){
		"missing": func(f fstest.MapFS) { f["main.sfz"] = &fstest.MapFile{Data: []byte(`#include "nothing.sfz"`)} },
		"escape":  func(f fstest.MapFS) { f["main.sfz"] = &fstest.MapFile{Data: []byte(`#include "../x.sfz"`)} },
		"cycle": func(f fstest.MapFS) {
			f["main.sfz"] = &fstest.MapFile{Data: []byte("#include \"main.sfz\"\n<region> sample=a.wav")}
		},
	}
	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			f := files("")
			mod(f)
			_, _, err := LoadWithOptions(f, "main.sfz", LoadOptions{})
			if !errors.Is(err, ErrFormat) {
				t.Errorf("error %v, want ErrFormat", err)
			}
		})
	}
	t.Run("depth option", func(t *testing.T) {
		f := files("#include \"x.sfz\"")
		f["x.sfz"] = &fstest.MapFile{Data: []byte("<region> sample=a.wav")}
		if _, _, err := LoadWithOptions(f, "main.sfz", LoadOptions{MaxIncludeDepth: 1}); err != nil {
			t.Errorf("depth 1: %v", err)
		}
		f["x.sfz"] = &fstest.MapFile{Data: []byte("#include \"y.sfz\"")}
		f["y.sfz"] = &fstest.MapFile{Data: []byte("<region> sample=a.wav")}
		if _, _, err := LoadWithOptions(f, "main.sfz", LoadOptions{MaxIncludeDepth: 1}); !errors.Is(err, ErrFormat) {
			t.Errorf("depth 2 with limit 1: %v", err)
		}
	})
}

// A region's key beats the key range and center inherited from its group,
// and an opcode beats key on the same level.
func TestKeyPrecedence(t *testing.T) {
	rs, info := regions(t, `
<group> lokey=0 hikey=127 pitch_keycenter=60
<region> sample=a.wav key=36
<region> sample=a.wav key=36 pitch_keycenter=40
<group> key=50
<region> sample=a.wav hikey=55
`)
	for i, want := range [][3]uint8{{36, 36, 36}, {36, 36, 40}, {50, 55, 50}} {
		r := rs[i]
		if got := [3]uint8{r.KeyLo, r.KeyHi, r.RootKey}; got != want {
			t.Errorf("region %d: lo, hi, root %v, want %v", i, got, want)
		}
	}
	if info.Unsupported["key"] != 0 {
		t.Error("key reported as unsupported")
	}
}

// An include written with another case is found, as samples are.
func TestIncludeIgnoresCase(t *testing.T) {
	fsys := files("#include \"Defs/Common.sfz\"\n")
	fsys["defs/common.sfz"] = &fstest.MapFile{Data: []byte("<region> sample=a.wav\n")}
	if wt, _ := load(t, fsys, LoadOptions{}); len(wt.Presets[0].Regions) != 1 {
		t.Errorf("%d regions", len(wt.Presets[0].Regions))
	}
}

// A long identifier after $ costs linear time, and variables that shrink
// the text earn no budget back.
func TestExpandBounds(t *testing.T) {
	// Enough variables that the map hashes its keys rather than scanning.
	var defs strings.Builder
	for i := range 32 {
		fmt.Fprintf(&defs, "#define $V%d 1\n", i)
	}
	long := defs.String() + "<region> sample=a.wav volume=$" + strings.Repeat("x", 900_000) + "\n"
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = LoadWithOptions(files(long), "main.sfz", LoadOptions{})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("a 900 kB identifier took more than 2 s")
	}
	p := &parser{l: &loader{}, vars: map[string]string{"LONGNAME": ""}, maxName: 8}
	if _, err := p.expand(strings.Repeat("$LONGNAME", 100)); err != nil || p.l.bytes != 0 {
		t.Errorf("shrinking expansion: bytes %d, err %v", p.l.bytes, err)
	}
}

func TestNoteNames(t *testing.T) {
	for s, want := range map[string]int{
		"c4": 60, "C4": 60, "c-1": 0, "g9": 127, "a4": 69, "c#4": 61, "db4": 61, "f#3": 54, "bb2": 46, "60": 60, "-1": -1,
	} {
		got, ok := parseNote(s)
		if !ok || got != want {
			t.Errorf("parseNote(%q) = %d, %v, want %d", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "h4", "c", "c#", "4c", "cc4"} {
		if _, ok := parseNote(s); ok {
			t.Errorf("parseNote(%q) is valid", s)
		}
	}
	rs, _ := regions(t, "<region> sample=a.wav lokey=c3 hikey=e3 pitch_keycenter=d3\n<region> sample=a.wav key=a4")
	if rs[0].KeyLo != 48 || rs[0].KeyHi != 52 || rs[0].RootKey != 50 {
		t.Errorf("%+v", rs[0])
	}
	if rs[1].KeyLo != 69 || rs[1].KeyHi != 69 || rs[1].RootKey != 69 {
		t.Errorf("%+v", rs[1])
	}
}

func TestUnits(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav lovel=20 hivel=90 pitch_keytrack=50 tune=-30 transpose=-2 volume=-6 amplitude=50 pan=-100
<region> sample=a.wav offset=10 end=59
<region> sample=a.wav volume=6
<region> sample=a.wav pan=250 amplitude=100
`)
	r := rs[0]
	if r.VelLo != 20 || r.VelHi != 90 {
		t.Errorf("velocity %d..%d", r.VelLo, r.VelHi)
	}
	near(t, "keytrack", r.ScaleTuning, 50)
	near(t, "tune", r.Tune, -230)
	near(t, "attenuation", r.Attenuation, 6-20*math.Log10(0.5))
	near(t, "pan", r.Pan, -1)
	if rs[1].Start != 10 || rs[1].End != 60 {
		t.Errorf("playback range %d..%d", rs[1].Start, rs[1].End)
	}
	if rs[2].Attenuation != -6 || !rs[2].Boost || len(info.Approximated) != 0 {
		t.Errorf("gain: %v %v", rs[2].Attenuation, info.Approximated)
	}
	near(t, "pan clamp", rs[3].Pan, 1)
}

func TestLoopModes(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav
<region> sample=a.wav loop_mode=no_loop loop_start=10 loop_end=20
<region> sample=a.wav loop_mode=loop_continuous
<region> sample=a.wav loop_mode=loop_sustain loop_start=10 loop_end=79
<region> sample=a.wav loopstart=5 loopend=30
<region> sample=a.wav loop_mode=one_shot
<region> sample=a.wav loop_mode=loop_continuous loop_start=40 loop_end=500
<region> sample=a.wav loop_mode=loop_continuous loop_start=40 loop_end=40
<region> sample=a.wav loop_mode=bogus
`)
	type loop struct {
		mode       synth.RegionLoop
		start, end int
	}
	want := []loop{
		{synth.RegionLoopNone, 0, 0},
		{synth.RegionLoopNone, 0, 0},
		{synth.RegionLoopContinuous, 0, 100},
		{synth.RegionLoopSustain, 10, 80},
		{synth.RegionLoopContinuous, 5, 31},
		{synth.RegionLoopNone, 0, 0},
		{synth.RegionLoopContinuous, 40, 100},
		{synth.RegionLoopNone, 0, 0},
		{synth.RegionLoopNone, 0, 0},
	}
	for i, r := range rs {
		if got := (loop{r.Loop, r.LoopStart, r.LoopEnd}); got != want[i] {
			t.Errorf("region %d: %+v, want %+v", i, got, want[i])
		}
	}
	if !rs[5].OneShot || rs[0].OneShot {
		t.Errorf("OneShot: one_shot %v, default %v", rs[5].OneShot, rs[0].OneShot)
	}
	if info.Invalid["loop_mode"] != 1 {
		t.Errorf("reports: %v %v", info.Approximated, info.Invalid)
	}
}

func TestEnvelopes(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav ampeg_delay=0.1 ampeg_attack=0.2 ampeg_hold=0.3 ampeg_decay=2 ampeg_sustain=50 ampeg_release=0.5
<region> sample=a.wav ampeg_sustain=0
<region> sample=a.wav ampeg_decay=1 ampeg_vel2attack=1 ampeg_vel2sustain=-50 lovel=127 hivel=127
<region> sample=a.wav pitcheg_depth=1200 pitcheg_attack=0.1 pitcheg_decay=1 pitcheg_sustain=50 pitcheg_release=2 pitcheg_delay=0.01 pitcheg_hold=0.02
<region> sample=a.wav fileg_depth=-600 fileg_attack=0.4 cutoff=1000
<region> sample=a.wav pitcheg_attack=0.4
`)
	ve := rs[0].VolumeEnvelope
	atten := 20 * math.Log10(2)
	near(t, "delay", ve.Delay, 0.1)
	near(t, "attack", ve.Attack, 0.2)
	near(t, "hold", ve.Hold, 0.3)
	near(t, "sustain", ve.Sustain, atten)
	// The decay keeps the SFZ time; VolumeCurveARIA gives it its shape.
	near(t, "decay", ve.Decay, 2)
	if rs[0].VolumeCurve != synth.VolumeCurveARIA {
		t.Errorf("volume curve %v, want VolumeCurveARIA", rs[0].VolumeCurve)
	}
	near(t, "release", ve.Release, 0.5)
	if rs[1].VolumeEnvelope.Sustain != 100 {
		t.Errorf("sustain 0 is %v dB", rs[1].VolumeEnvelope.Sustain)
	}
	// The vel2 opcodes are note on modulators: at velocity 127 the attack
	// is 1 s and the sustain 100-50 percent.
	// A modulated time of 0 starts from the timecents floor, 1/1024 s.
	near(t, "base attack", rs[2].VolumeEnvelope.Attack, 1.0/1024)
	near(t, "vel2attack", modAt(t, rs[2], synth.ModDestVolAttack, 127), timecents(1)-timecents(0))
	near(t, "vel2attack at 0", modAt(t, rs[2], synth.ModDestVolAttack, 0), 0)
	near(t, "vel2sustain", modAt(t, rs[2], synth.ModDestVolSustain, 127), atten)
	if len(info.Approximated) != 0 {
		t.Errorf("approximated: %v", info.Approximated)
	}

	me := rs[3].ModulationEnvelope
	near(t, "pitch depth", rs[3].ModEnvToPitch, 1200)
	near(t, "mod attack", me.Attack, 0.1)
	near(t, "mod sustain", me.Sustain, 0.5)
	// The decay keeps the SFZ time; VolumeCurveARIA gives it its shape.
	near(t, "mod decay", me.Decay, 1)
	if rs[3].ModulationCurve != synth.VolumeCurveARIA {
		t.Errorf("modulation curve %v, want VolumeCurveARIA", rs[3].ModulationCurve)
	}
	near(t, "mod release", me.Release, 2)
	near(t, "filter env depth", rs[4].ModEnvToFilter, -600)
	near(t, "filter env attack", rs[4].ModulationEnvelope.Attack, 0.4)
	near(t, "filter env sustain", rs[4].ModulationEnvelope.Sustain, 1)
	// An envelope without depth does nothing and is not reported.
	if rs[5].ModulationEnvelope != (synth.DAHDSR{}) || len(info.Unsupported) != 0 {
		t.Errorf("no depth: %+v %v", rs[5].ModulationEnvelope, info.Unsupported)
	}
}

func TestFilterAndLFO(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav cutoff=2000 resonance=6
<region> sample=a.wav cutoff=2000 fil_type=lpf_6p
<region> sample=a.wav cutoff=2000 fil_type=comb
<region> sample=a.wav resonance=6
<region> sample=a.wav cutoff=30000
<region> sample=a.wav amplfo_freq=4 amplfo_delay=0.5 amplfo_depth=3 pitchlfo_freq=5 pitchlfo_depth=20 pitchlfo_delay=0.1 fillfo_freq=2 fillfo_depth=400
`)
	near(t, "cutoff", rs[0].FilterCutoff, 2000)
	near(t, "Q", rs[0].FilterQ, 6)
	if rs[1].FilterCutoff != 2000 || rs[2].FilterCutoff != 0 || rs[3].FilterCutoff != 0 || rs[4].FilterCutoff != 0 {
		t.Errorf("cutoffs: %v %v %v %v", rs[1].FilterCutoff, rs[2].FilterCutoff, rs[3].FilterCutoff, rs[4].FilterCutoff)
	}
	if info.Approximated["fil_type=lpf_6p"] != 1 || info.Unsupported["fil_type=comb"] != 1 {
		t.Errorf("reports: %v %v", info.Approximated, info.Unsupported)
	}
	r := rs[5]
	near(t, "volume depth", r.ModLFOToVolume, 3)
	near(t, "filter depth", r.ModLFOToFilter, 400)
	// The shared LFO takes the filter LFO's rate.
	near(t, "mod lfo", r.ModulationLFO.Frequency, 2)
	near(t, "vibrato", r.VibLFOToPitch, 20)
	near(t, "vibrato rate", r.VibratoLFO.Frequency, 5)
	near(t, "vibrato delay", r.VibratoLFO.Delay, 0.1)
	if info.Approximated["amplfo_*"] != 1 {
		t.Errorf("approximated: %v", info.Approximated)
	}
}

func TestExclusiveClasses(t *testing.T) {
	rs, _ := regions(t, `
<region> sample=a.wav key=42 group=1 off_by=2
<region> sample=a.wav key=44 group=1 off_by=2
<region> sample=a.wav key=46 group=2
<region> sample=a.wav key=36 group=7
<region> sample=a.wav key=37 group=5 off_by=6
<region> sample=a.wav key=38 group=6
<region> sample=a.wav key=39
`)
	got := []int{}
	for _, r := range rs {
		got = append(got, r.ExclusiveClass)
	}
	// Groups 1 and 2 are one class, 5 and 6 another, 7 is cut by nothing.
	if want := []int{1, 1, 1, 0, 2, 2, 0}; !slices.Equal(got, want) {
		t.Errorf("classes %v, want %v", got, want)
	}
}

func TestSkippedRegions(t *testing.T) {
	rs, info := regions(t, `
<region> sample=a.wav
<region> key=60
<region> sample=
<region> sample=*sine
<region> sample=a.wav lokey=70 hikey=60
<region> sample=a.wav lovel=100 hivel=10
<region> sample=a.wav key=-1
<region> sample=nothing.wav
<region> sample=a.wav offset=100
<region> sample=a.wav end=-1
<region> sample=a.wav amplitude=0
`)
	if len(rs) != 1 || info.Regions != 1 {
		t.Fatalf("%d regions", len(rs))
	}
	got := [...]int{info.SkippedEmpty, info.SkippedGenerated, info.SkippedRange, info.SkippedMissing, info.SkippedUndecodable}
	if want := [...]int{5, 1, 3, 1, 0}; got != want {
		t.Errorf("skips (empty, generated, range, missing, undecodable) %v, want %v", got, want)
	}
	if info.Unsupported["sample=*"] != 1 {
		t.Errorf("unsupported: %v", info.Unsupported)
	}
}

func TestUnsupportedReport(t *testing.T) {
	_, info := regions(t, `
<control> default_path= set_cc700=100 set_cc800=64 label_cc1=Mod hint_x=1 note_offset=2
<curve> curve_index=1 v000=0 v127=1
<effect> type=reverb
<global> amp_veltrack=50 cutoff_oncc1=2000 pitchlfo_freq_oncc1=3
<group> sw_last=36 lochan=1 region_label=x
<region> sample=a.wav
<region> sample=a.wav cutoff_oncc1=100 volume_oncc132=3
`)
	want := map[string]int{
		"set_cc": 2, "note_offset": 1, "<curve>": 0, "<effect>": 1,
		"amp_veltrack": 0, "cutoff_oncc1": 2, "cutoff": 0,
		"sw_last": 2, "lochan": 2, "pitchlfo_freq_oncc1": 2, "volume_oncc132": 1,
	}
	for k, v := range want {
		if info.Unsupported[k] != v {
			t.Errorf("Unsupported[%q] = %d, want %d", k, info.Unsupported[k], v)
		}
	}
	for _, silent := range []string{"region_label", "label_cc1", "hint_x"} {
		if _, ok := info.Unsupported[silent]; ok {
			t.Errorf("%s is reported", silent)
		}
	}
}

func TestInvalidValues(t *testing.T) {
	rs, info := regions(t, "<region> sample=a.wav volume=loud pan=NaN lokey=zz tune=1e999")
	r := rs[0]
	if r.Attenuation != 0 || r.Pan != 0 || r.KeyLo != 0 || r.Tune != 0 {
		t.Errorf("defaults not used: %+v", r)
	}
	if info.Invalid["volume"] != 1 || info.Invalid["pan"] != 1 || info.Invalid["lokey"] != 1 || info.Invalid["tune"] != 1 {
		t.Errorf("invalid: %v", info.Invalid)
	}
}

func TestSamplePaths(t *testing.T) {
	fsys := files("")
	fsys["samples/My Piano C4.wav"] = &fstest.MapFile{Data: rampWav(20)}
	fsys["Samples/Upper.WAV"] = &fstest.MapFile{Data: rampWav(30)}
	fsys["main.sfz"] = &fstest.MapFile{Data: []byte(`
<control> default_path=samples\
<region> sample=My Piano C4.wav lokey=0 hikey=10
<region> sample=My Piano C4.wav lokey=11 hikey=20
<region> sample=../Samples/upper.wav lokey=21 hikey=30 volume=-2
<region> sample=../a.wav lokey=31 hikey=40
<region> sample=../../a.wav lokey=41 hikey=50
`)}
	wt, info := load(t, fsys, LoadOptions{})
	rs := wt.Presets[0].Regions
	if len(rs) != 4 || info.SkippedMissing != 1 {
		t.Fatalf("regions %d, info %+v", len(rs), info)
	}
	// Equal paths share one sample.
	if rs[0].Sample != rs[1].Sample || len(wt.Samples) != 3 {
		t.Errorf("samples %d, indices %d %d", len(wt.Samples), rs[0].Sample, rs[1].Sample)
	}
	if got := wt.Samples[rs[2].Sample]; got.Name != "Samples/upper.wav" || len(got.Data) != 30 {
		t.Errorf("case-insensitive sample %q %d", got.Name, len(got.Data))
	}
	if info.Samples != 3 || info.SampleFrames != 20+30+100 {
		t.Errorf("totals %+v", info)
	}
}

func TestMultichannelDownmix(t *testing.T) {
	fsys := files("<region> sample=st.wav")
	fsys["st.wav"] = &fstest.MapFile{Data: wavBytes(8000, 3, []int16{16384, -16384, 0, 16384, 0, 0, 0, 0, 0})}
	wt, _ := load(t, fsys, LoadOptions{})
	d := wt.Samples[0].Data
	if len(wt.Samples) != 1 || wt.Presets[0].Regions[0].Stereo || len(d) != 3 || d[0] != 0 || d[1] < 0.166 || d[1] > 0.167 || d[2] != 0 {
		t.Errorf("downmix %v, %d samples", d, len(wt.Samples))
	}
}

func TestUndecodableSample(t *testing.T) {
	fsys := files("<region> sample=bad.wav\n<region> sample=a.wav")
	fsys["bad.wav"] = &fstest.MapFile{Data: []byte("this is not audio at all")}
	_, info := load(t, fsys, LoadOptions{})
	if info.SkippedUndecodable != 1 || info.Regions != 1 {
		t.Errorf("info %+v", info)
	}
}

func TestMalformed(t *testing.T) {
	for name, text := range map[string]string{
		"empty":                "",
		"only comments":        "// nothing\n/* here */",
		"no regions":           "<global> volume=1",
		"unterminated header":  "<region sample=a.wav",
		"no sample":            "<region> key=60",
		"all samples missing":  "<region> sample=zzz.wav",
		"binary":               "\x00\x01\x02<>\xff=\xfe",
		"empty opcode name":    "<region> =a.wav",
		"unterminated comment": "<region> sample=a.wav /* never closed",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := LoadWithOptions(files(text), "main.sfz", LoadOptions{})
			if name == "unterminated comment" {
				if err != nil {
					t.Errorf("error %v", err)
				}
				return
			}
			if !errors.Is(err, ErrFormat) {
				t.Errorf("error %v, want ErrFormat", err)
			}
		})
	}
	if _, err := Load(files(""), "missing.sfz"); err == nil || errors.Is(err, ErrFormat) {
		t.Errorf("missing file: %v", err)
	}
	if _, err := Load(files(""), "../main.sfz"); err == nil {
		t.Error("a name outside the file system loaded")
	}
}

func TestLimits(t *testing.T) {
	text := "<region> sample=a.wav\n<region> sample=b.wav\n<region> sample=a.wav key=1"
	if _, _, err := LoadWithOptions(files(text), "main.sfz", LoadOptions{MaxRegions: 2}); !errors.Is(err, ErrFormat) {
		t.Errorf("region limit: %v", err)
	}
	if _, _, err := LoadWithOptions(files(text), "main.sfz", LoadOptions{MaxRegions: 3}); err != nil {
		t.Errorf("region limit 3: %v", err)
	}
	// a.wav has 100 frames and b.wav 50: 120 is enough for neither pair.
	if _, _, err := LoadWithOptions(files(text), "main.sfz", LoadOptions{MaxSampleFrames: 120}); !errors.Is(err, ErrFormat) {
		t.Errorf("frame limit: %v", err)
	}
	if _, _, err := LoadWithOptions(files(text), "main.sfz", LoadOptions{MaxSampleFrames: 150}); err != nil {
		t.Errorf("frame limit 150: %v", err)
	}
	// Opcodes per section are bounded.
	var b strings.Builder
	b.WriteString("<global>")
	for i := range 3000 {
		b.WriteString(" x" + string(rune('a'+i%26)) + strings.Repeat("y", i/26) + "=1")
	}
	b.WriteString("\n<region> sample=a.wav")
	_, info := load(t, files(b.String()), LoadOptions{})
	if info.Unsupported["(opcode limit)"] == 0 || len(info.Unsupported) > maxNames+1 {
		t.Errorf("unsupported map has %d names", len(info.Unsupported))
	}
}

func TestPlacementAndMap(t *testing.T) {
	wt, _ := load(t, files("<region> sample=a.wav"), LoadOptions{Bank: synth.DrumBank, Program: 5, Name: "Kit"})
	if p := wt.Presets[0]; p.Bank != synth.DrumBank || p.Program != 5 || p.Name != "Kit" || wt.Name != "Kit" {
		t.Errorf("preset %+v, wavetable %q", p, wt.Name)
	}

	fsys := files("")
	fsys["one.sfz"] = &fstest.MapFile{Data: []byte("<region> sample=a.wav")}
	fsys["two.sfz"] = &fstest.MapFile{Data: []byte("<region> sample=a.wav\n<region> sample=b.wav")}
	wt, info, err := LoadMap(fsys, []Entry{{"two.sfz", 0, 4}, {"one.sfz", 0, 0}}, LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(wt.Presets) != 2 || wt.Presets[0].Program != 0 || wt.Presets[1].Program != 4 || len(wt.Presets[1].Regions) != 2 {
		t.Errorf("presets %+v", wt.Presets)
	}
	// The sample a.wav is shared by both files.
	if len(wt.Samples) != 2 || info.Samples != 2 || info.Files != 2 || info.Regions != 3 {
		t.Errorf("samples %d, info %+v", len(wt.Samples), info)
	}
	if _, _, err := LoadMap(fsys, []Entry{{"one.sfz", 0, 0}, {"two.sfz", 0, 0}}, LoadOptions{}); !errors.Is(err, ErrFormat) {
		t.Errorf("duplicate placement: %v", err)
	}
	if _, _, err := LoadMap(fsys, []Entry{{"gone.sfz", 0, 0}}, LoadOptions{}); err == nil {
		t.Error("missing file in a map")
	}
}

func TestCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, info, err := LoadWithOptions(files("<region> sample=a.wav"), "main.sfz", LoadOptions{Context: ctx})
	if err == nil || info.SkippedUndecodable != 1 {
		// The sample fails to open, so no region remains.
		t.Errorf("error %v, info %+v", err, info)
	}
}

// TestRenderPitch plays a sine sample through the synthesizer and measures
// the frequency of the notes.
func TestRenderPitch(t *testing.T) {
	const rate = 48000
	fsys := fstest.MapFS{
		"main.sfz": {Data: []byte(`
<group> loop_mode=loop_continuous loop_start=0 loop_end=47999
<region> sample=a440.wav pitch_keycenter=a4 lokey=0 hikey=80
<region> sample=a440.wav pitch_keycenter=a4 lokey=81 hikey=127 transpose=-12 tune=100
`)},
		"a440.wav": {Data: sineWav(rate, 440)},
	}
	wt, _ := load(t, fsys, LoadOptions{})
	hz := func(key uint8) float64 {
		s, err := synth.NewRenderer[float32](audio.Format{
			RateHz: rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		}, wt)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Schedule(0, midi.Message{Status: midi.NoteOn, Data1: key, Data2: 127}); err != nil {
			t.Fatal(err)
		}
		buf := audio.NewBuffer[float32](2, rate)
		if n, err := s.ReadFrames(buf); err != nil || n != rate {
			t.Fatalf("ReadFrames = %d, %v", n, err)
		}
		// Count rising zero crossings in the second half, and the span.
		d := buf[0][rate/4:]
		first, last, count := -1, 0, 0
		for i := 1; i < len(d); i++ {
			if d[i-1] < 0 && d[i] >= 0 {
				if first < 0 {
					first = i
				}
				last = i
				count++
			}
		}
		if count < 10 {
			t.Fatalf("key %d: %d crossings, silent?", key, count)
		}
		return float64(count-1) * rate / float64(last-first)
	}
	for key, want := range map[uint8]float64{
		69: 440, 57: 220, 81: 440 * math.Pow(2, 100.0/1200),
	} {
		if got := hz(key); math.Abs(got/want-1) > 0.01 {
			t.Errorf("key %d plays %.1f Hz, want %.1f", key, got, want)
		}
	}
}
