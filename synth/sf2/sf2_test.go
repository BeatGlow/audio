package sf2

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"runtime"
	"testing"

	"github.com/BeatGlow/audio/synth"
)

func mustLoad(t *testing.T, bk tBank) (*synth.Wavetable, Info) {
	t.Helper()
	wt, info, err := LoadWithOptions(bytes.NewReader(bk.bytes()), LoadOptions{})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return wt, info
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestMinimalBank(t *testing.T) {
	wt, info := mustLoad(t, simpleBank(nil))
	if wt.Name != "test bank" || info.Name != "test bank" || info.Engine != "EMU8000" || info.Copyright != "test" {
		t.Errorf("names: %q %+v", wt.Name, info)
	}
	if info.VersionMajor != 2 || info.VersionMinor != 4 {
		t.Errorf("version %d.%d", info.VersionMajor, info.VersionMinor)
	}
	if info.Presets != 1 || info.Instruments != 1 || info.Samples != 1 || info.Regions != 1 {
		t.Errorf("counts: %+v", info)
	}
	if len(wt.Presets) != 1 || wt.Presets[0].Name != "Piano" || len(wt.Presets[0].Regions) != 1 {
		t.Fatalf("presets: %+v", wt.Presets)
	}
	s := wt.Samples[0]
	if s.Name != "ramp" || s.RateHz != 22050 || len(s.Data) != 64 {
		t.Errorf("sample: %q %d %d", s.Name, s.RateHz, len(s.Data))
	}
	if s.Data[0] != -3000.0/32768 || s.Data[63] != float32(63*100-3000)/32768 {
		t.Errorf("sample data %v %v", s.Data[0], s.Data[63])
	}
	r := wt.Presets[0].Regions[0]
	want := synth.Region{
		KeyHi: 127, VelHi: 127, RootKey: 60, ScaleTuning: 100, FixedKey: -1, FixedVelocity: -1,
		LoopStart: 4, LoopEnd: 62, Start: 0, End: 64,
		VolumeEnvelope:     synth.DAHDSR{Delay: 1.0 / 1024, Attack: 1.0 / 1024, Hold: 1.0 / 1024, Decay: 1.0 / 1024, Release: 1.0 / 1024},
		ModulationEnvelope: synth.DAHDSR{Delay: 1.0 / 1024, Attack: 1.0 / 1024, Hold: 1.0 / 1024, Decay: 1.0 / 1024, Release: 1.0 / 1024, Sustain: 1},
		ConvexModAttack:    true,
		ModulationLFO:      synth.LFO{Delay: 1.0 / 1024, Frequency: 8.176},
		VibratoLFO:         synth.LFO{Delay: 1.0 / 1024, Frequency: 8.176},
	}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("region\n got %+v\nwant %+v", r, want)
	}
}

func TestSm24(t *testing.T) {
	bk := simpleBank(nil)
	bk.sm24 = true
	bk.samples[0].data = []int16{100, -100, 32767, -32768}
	bk.samples[0].low = []byte{0x80, 0x01, 0xff, 0x00}
	bk.samples[0].loopStart, bk.samples[0].loopEnd = 0, 0
	wt, _ := mustLoad(t, bk)
	want := []float32{
		float32((100<<8)|0x80) / (1 << 23), float32((-100<<8)|0x01) / (1 << 23),
		float32((32767<<8)|0xff) / (1 << 23), float32(-32768<<8) / (1 << 23),
	}
	for i, w := range want {
		if wt.Samples[0].Data[i] != w {
			t.Errorf("frame %d = %v, want %v", i, wt.Samples[0].Data[i], w)
		}
	}
}

func TestUnitConversions(t *testing.T) {
	bk := simpleBank([]tGen{
		g(genInitialAttenuation, 100), g(genPan, 250),
		g(genDelayVolEnv, 1200), g(genAttackVolEnv, -1200), g(genHoldVolEnv, 0),
		g(genDecayVolEnv, noTime), g(genReleaseVolEnv, 2400), g(genSustainVolEnv, 200),
		g(genDelayModEnv, 2400), g(genAttackModEnv, 1200), g(genHoldModEnv, -2400),
		g(genDecayModEnv, 0), g(genReleaseModEnv, -1200), g(genSustainModEnv, 250),
		g(genDelayModLFO, 1200), g(genFreqModLFO, 2400), g(genDelayVibLFO, 0), g(genFreqVibLFO, 1200),
		g(genInitialFilterFc, 2400), g(genInitialFilterQ, 150),
		g(genModLfoToPitch, 100), g(genVibLfoToPitch, 50), g(genModEnvToPitch, -300),
		g(genModEnvToFilterFc, 1200), g(genModLfoToFilterFc, 700), g(genModLfoToVolume, -60),
		g(genKeynumToVolEnvHold, 10), g(genKeynumToVolEnvDecay, -20),
		g(genKeynumToModEnvHold, 30), g(genKeynumToModEnvDecay, -40),
		g(genReverbEffectsSend, 250), g(genChorusEffectsSend, 500),
		g(genCoarseTune, 2), g(genFineTune, -30), g(genScaleTuning, 50),
		g(genExclusiveClass, 7), g(genOverridingRootKey, 72), g(genKeynum, 64), g(genVelocity, 100),
	})
	bk.samples[0].correction = 5
	wt, _ := mustLoad(t, bk)
	r := wt.Presets[0].Regions[0]
	near(t, "Attenuation", r.Attenuation, 0.4*10)
	near(t, "Pan", r.Pan, 0.5)
	ve := r.VolumeEnvelope
	near(t, "vol delay", ve.Delay, 2)
	near(t, "vol attack", ve.Attack, 0.5)
	near(t, "vol hold", ve.Hold, 1)
	near(t, "vol decay", ve.Decay, 0)
	near(t, "vol release", ve.Release, 4)
	near(t, "vol sustain", ve.Sustain, 20)
	me := r.ModulationEnvelope
	near(t, "mod delay", me.Delay, 4)
	near(t, "mod attack", me.Attack, 2)
	near(t, "mod hold", me.Hold, 0.25)
	near(t, "mod decay", me.Decay, 1)
	near(t, "mod release", me.Release, 0.5)
	near(t, "mod sustain", me.Sustain, 0.75)
	near(t, "mod lfo delay", r.ModulationLFO.Delay, 2)
	near(t, "mod lfo freq", r.ModulationLFO.Frequency, 8.176*4)
	near(t, "vib lfo delay", r.VibratoLFO.Delay, 1)
	near(t, "vib lfo freq", r.VibratoLFO.Frequency, 8.176*2)
	near(t, "cutoff", r.FilterCutoff, 8.176*4)
	near(t, "Q", r.FilterQ, 15)
	near(t, "ModLFOToPitch", r.ModLFOToPitch, 100)
	near(t, "VibLFOToPitch", r.VibLFOToPitch, 50)
	near(t, "ModEnvToPitch", r.ModEnvToPitch, -300)
	near(t, "ModEnvToFilter", r.ModEnvToFilter, 1200)
	near(t, "ModLFOToFilter", r.ModLFOToFilter, 700)
	near(t, "ModLFOToVolume", r.ModLFOToVolume, -6)
	near(t, "KeyToVolHold", r.KeyToVolHold, 10)
	near(t, "KeyToVolDecay", r.KeyToVolDecay, -20)
	near(t, "KeyToModHold", r.KeyToModHold, 30)
	near(t, "KeyToModDecay", r.KeyToModDecay, -40)
	near(t, "Reverb", r.ReverbSend, 0.25)
	near(t, "Chorus", r.ChorusSend, 0.5)
	near(t, "Tune", r.Tune, 175)
	near(t, "ScaleTuning", r.ScaleTuning, 50)
	if r.ExclusiveClass != 7 || r.RootKey != 72 || r.FixedKey != 64 || r.FixedVelocity != 100 {
		t.Errorf("overrides: class %d root %d key %d vel %d", r.ExclusiveClass, r.RootKey, r.FixedKey, r.FixedVelocity)
	}
}

func TestOpenFilterAndClamping(t *testing.T) {
	bk := simpleBank([]tGen{g(genInitialFilterFc, 20000), g(genPan, -900), g(genInitialAttenuation, 5000), g(genScaleTuning, 5000)})
	wt, _ := mustLoad(t, bk)
	r := wt.Presets[0].Regions[0]
	if r.FilterCutoff != 0 {
		t.Errorf("open filter = %v Hz, want 0", r.FilterCutoff)
	}
	near(t, "Pan", r.Pan, -1)
	near(t, "Attenuation", r.Attenuation, 0.4*144)
	near(t, "ScaleTuning", r.ScaleTuning, 1200)
}

func TestInvalidOriginalPitch(t *testing.T) {
	bk := simpleBank(nil)
	bk.samples[0].pitch = 255
	wt, _ := mustLoad(t, bk)
	if k := wt.Presets[0].Regions[0].RootKey; k != 60 {
		t.Errorf("root key %d, want 60", k)
	}
}

func TestGeneratorCombination(t *testing.T) {
	bk := tBank{
		name: "combine",
		presets: []tPreset{{name: "P", zones: [][]tGen{
			{g(genInitialAttenuation, 50), g(genCoarseTune, 1)}, // global zone.
			{g(genFineTune, 5), g(genKeynum, 5), g(genSampleModes, 1), inst(0)},
		}}},
		insts: []tInst{{name: "I", zones: [][]tGen{
			{g(genInitialAttenuation, 100), g(genPan, 200), g(genFineTune, 10)}, // global zone.
			{rng(genKeyRange, 0, 59), g(genInitialAttenuation, 200), sample(0)},
			{rng(genKeyRange, 60, 127), sample(0)},
		}}},
		samples: []tSample{rampSample("s", 64)},
	}
	wt, _ := mustLoad(t, bk)
	rs := wt.Presets[0].Regions
	if len(rs) != 2 {
		t.Fatalf("%d regions, want 2", len(rs))
	}
	// Local instrument value replaces the global one; preset adds.
	near(t, "zone1 attenuation", rs[0].Attenuation, 0.4*25)
	near(t, "zone2 attenuation", rs[1].Attenuation, 0.4*15)
	near(t, "zone1 pan", rs[0].Pan, 0.4)
	near(t, "zone1 tune", rs[0].Tune, 115)
	if rs[0].FixedKey != -1 || rs[0].Loop != synth.RegionLoopNone {
		t.Errorf("instrument-only generators leaked from the preset: key %d loop %d", rs[0].FixedKey, rs[0].Loop)
	}
	if rs[0].KeyLo != 0 || rs[0].KeyHi != 59 || rs[1].KeyLo != 60 || rs[1].KeyHi != 127 {
		t.Errorf("ranges %d-%d %d-%d", rs[0].KeyLo, rs[0].KeyHi, rs[1].KeyLo, rs[1].KeyHi)
	}
}

func TestPresetValueClampsSum(t *testing.T) {
	bk := simpleBank([]tGen{g(genInitialAttenuation, 1000), g(genDelayVolEnv, 4000)},
		g(genInitialAttenuation, 1000), g(genDelayVolEnv, 4000))
	wt, _ := mustLoad(t, bk)
	r := wt.Presets[0].Regions[0]
	near(t, "attenuation", r.Attenuation, 0.4*144)
	near(t, "delay", r.VolumeEnvelope.Delay, math.Exp2(5000.0/1200))
}

func TestNoTimeIgnoresPresetOffset(t *testing.T) {
	bk := simpleBank([]tGen{g(genAttackVolEnv, noTime)}, g(genAttackVolEnv, 1200))
	wt, _ := mustLoad(t, bk)
	near(t, "attack", wt.Presets[0].Regions[0].VolumeEnvelope.Attack, 0)
}

func TestRangeIntersection(t *testing.T) {
	bk := tBank{
		name: "ranges",
		presets: []tPreset{{name: "P", zones: [][]tGen{
			{rng(genKeyRange, 0, 63), inst(0)},
			{rng(genKeyRange, 64, 127), rng(genVelRange, 0, 100), inst(0)},
		}}},
		insts: []tInst{{name: "I", zones: [][]tGen{
			{rng(genKeyRange, 0, 95), sample(0)},
			{rng(genKeyRange, 96, 127), rng(genVelRange, 50, 127), sample(0)},
		}}},
		samples: []tSample{rampSample("s", 64)},
	}
	wt, info := mustLoad(t, bk)
	type kv struct{ kl, kh, vl, vh uint8 }
	var got []kv
	for _, r := range wt.Presets[0].Regions {
		got = append(got, kv{r.KeyLo, r.KeyHi, r.VelLo, r.VelHi})
	}
	want := []kv{{0, 63, 0, 127}, {64, 95, 0, 100}, {96, 127, 50, 100}}
	if len(got) != len(want) {
		t.Fatalf("regions %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("region %d = %v, want %v", i, got[i], want[i])
		}
	}
	if info.Regions != 3 {
		t.Errorf("Regions = %d", info.Regions)
	}
}

func TestMisplacedRangeIgnored(t *testing.T) {
	// A key range that is not the first generator is ignored.
	bk := simpleBank([]tGen{g(genPan, 0), rng(genKeyRange, 10, 20)})
	wt, _ := mustLoad(t, bk)
	r := wt.Presets[0].Regions[0]
	if r.KeyLo != 0 || r.KeyHi != 127 {
		t.Errorf("range %d-%d, want 0-127", r.KeyLo, r.KeyHi)
	}
}

func TestLoopModes(t *testing.T) {
	var zones [][]tGen
	for mode := range 4 {
		zones = append(zones, []tGen{rng(genKeyRange, mode, mode), g(genSampleModes, mode), sample(0)})
	}
	bk := simpleBank(nil)
	bk.insts[0].zones = zones
	wt, _ := mustLoad(t, bk)
	want := []synth.RegionLoop{synth.RegionLoopNone, synth.RegionLoopContinuous, synth.RegionLoopNone, synth.RegionLoopSustain}
	for i, r := range wt.Presets[0].Regions {
		if r.Loop != want[i] {
			t.Errorf("mode %d -> loop %d, want %d", i, r.Loop, want[i])
		}
		if r.LoopStart != 4 || r.LoopEnd != 62 {
			t.Errorf("mode %d loop %d-%d", i, r.LoopStart, r.LoopEnd)
		}
	}
}

func TestOffsets(t *testing.T) {
	bk := simpleBank([]tGen{
		g(genSampleModes, 1), g(genStartAddrsOffset, 2), g(genEndAddrsOffset, -3),
		g(genStartloopAddrsOffset, 1), g(genEndloopAddrsOffset, -1),
	})
	wt, _ := mustLoad(t, bk)
	r := wt.Presets[0].Regions[0]
	if r.Start != 2 || r.End != 61 || r.LoopStart != 5 || r.LoopEnd != 61 {
		t.Errorf("start %d end %d loop %d-%d", r.Start, r.End, r.LoopStart, r.LoopEnd)
	}
}

func TestCoarseOffsets(t *testing.T) {
	bk := simpleBank([]tGen{g(genStartAddrsCoarseOffset, 1)})
	bk.samples[0] = tSample{name: "long", data: make([]int16, 40000), rate: 8000, pitch: 60}
	wt, _ := mustLoad(t, bk)
	r := wt.Presets[0].Regions[0]
	if r.Start != 32768 || r.End != 40000 {
		t.Errorf("start %d end %d", r.Start, r.End)
	}
}

func TestInvalidLoopDoesNotLoop(t *testing.T) {
	bk := simpleBank([]tGen{g(genSampleModes, 1), g(genStartloopAddrsOffset, 100)})
	wt, _ := mustLoad(t, bk)
	if l := wt.Presets[0].Regions[0].Loop; l != synth.RegionLoopNone {
		t.Errorf("loop %d, want none", l)
	}
}

func TestSkippedZones(t *testing.T) {
	bk := tBank{
		name: "skips",
		presets: []tPreset{{name: "P", zones: [][]tGen{
			{inst(0)},
			{inst(9)}, // missing instrument.
		}}},
		insts: []tInst{{name: "I", zones: [][]tGen{
			{rng(genKeyRange, 0, 9), sample(0)},                                 // ok.
			{rng(genKeyRange, 10, 19), sample(1)},                               // ROM.
			{rng(genKeyRange, 20, 29), sample(2)},                               // empty sample.
			{rng(genKeyRange, 30, 39), sample(7)},                               // missing sample.
			{rng(genKeyRange, 40, 49), g(genStartAddrsOffset, 1000), sample(0)}, // no frames left.
		}}},
		samples: []tSample{
			rampSample("ok", 64),
			{name: "rom", data: make([]int16, 8), rate: 8000, pitch: 60, typ: 0x8001},
			{name: "empty", rate: 8000, pitch: 60},
		},
	}
	wt, info := mustLoad(t, bk)
	if info.Regions != 1 || len(wt.Presets[0].Regions) != 1 {
		t.Errorf("regions %d", info.Regions)
	}
	if info.SkippedROM != 1 || info.SkippedEmpty != 2 || info.SkippedMissing != 2 {
		t.Errorf("skips: %+v", info)
	}
	if len(wt.Samples) != 3 || len(wt.Samples[1].Data) != 0 || len(wt.Samples[2].Data) != 0 {
		t.Errorf("samples keep their index: %d", len(wt.Samples))
	}
}

func TestPresetsSorted(t *testing.T) {
	bk := simpleBank(nil)
	z := bk.presets[0].zones
	bk.presets = []tPreset{
		{name: "drums", bank: DrumBank, num: 0, zones: z},
		{name: "b0p5", bank: 0, num: 5, zones: z},
		{name: "b0p1", bank: 0, num: 1, zones: z},
		{name: "b1p0", bank: 1, num: 0, zones: z},
	}
	wt, _ := mustLoad(t, bk)
	var names []string
	for _, p := range wt.Presets {
		names = append(names, p.Name)
	}
	want := []string{"b0p1", "b0p5", "b1p0", "drums"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("order %v, want %v", names, want)
		}
	}
	if wt.Presets[3].Bank != synth.DrumBank {
		t.Errorf("drum bank %d", wt.Presets[3].Bank)
	}
}

// DrumBank mirrors synth.DrumBank for the table above.
const DrumBank = synth.DrumBank

func TestLeniency(t *testing.T) {
	t.Run("missing terminal bags", func(t *testing.T) {
		bk := simpleBank([]tGen{g(genPan, 100)})
		bk.noTermBag = true
		wt, _ := mustLoad(t, bk)
		near(t, "pan", wt.Presets[0].Regions[0].Pan, 0.2)
	})
	t.Run("missing final pad", func(t *testing.T) {
		bk := simpleBank(nil)
		raw := bk.bytes()
		// Replace the INFO list with one whose last chunk is odd and unpadded.
		info := append([]byte("INFO"), chunk("ifil", le([2]uint16{2, 4}))...)
		info = append(info, "INAM"...)
		info = append(info, 3, 0, 0, 0, 'a', 'b', 'c')
		infoChunk := append([]byte("LIST"), le(uint32(len(info)))...)
		infoChunk = append(infoChunk, info...)
		infoChunk = append(infoChunk, 0) // pad of the odd LIST chunk itself.
		rest := raw[12+len(bk.info()):]
		file := append(append([]byte("RIFF"), le(uint32(0))...), "sfbk"...)
		file = append(append(file, infoChunk...), rest...)
		_, info2, err := LoadWithOptions(bytes.NewReader(file), LoadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if info2.Name != "abc" {
			t.Errorf("name %q", info2.Name)
		}
	})
	t.Run("unknown chunks", func(t *testing.T) {
		raw := simpleBank(nil).bytes()
		file := append(append([]byte{}, raw[:12]...), chunk("JUNK", []byte("xyz"))...)
		file = append(file, raw[12:]...)
		if _, err := Load(bytes.NewReader(file)); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("no isng or INAM", func(t *testing.T) {
		bk := simpleBank(nil)
		raw := bk.bytes()
		info := list("INFO", chunk("ifil", le([2]uint16{2, 1})))
		file := append(append([]byte{}, raw[:12]...), info...)
		file = append(file, raw[12+len(bk.info()):]...)
		_, i, err := LoadWithOptions(bytes.NewReader(file), LoadOptions{})
		if err != nil || i.Name != "" || i.VersionMinor != 1 {
			t.Fatalf("%v %+v", err, i)
		}
	})
	t.Run("zero rate", func(t *testing.T) {
		bk := simpleBank(nil)
		bk.samples[0].rate = 0
		wt, _ := mustLoad(t, bk)
		if wt.Samples[0].RateHz != 44100 {
			t.Errorf("rate %d", wt.Samples[0].RateHz)
		}
	})
}

func TestSampleSharing(t *testing.T) {
	bk := simpleBank(nil)
	bk.samples = append(bk.samples, bk.samples[0])
	bk.samples[1].name = "twin"
	wt, _ := mustLoad(t, bk)
	if len(wt.Samples) != 2 || len(wt.Samples[1].Data) != 64 {
		t.Fatalf("samples %d", len(wt.Samples))
	}
}

func TestRegionLimit(t *testing.T) {
	bk := simpleBank(nil)
	bk.insts[0].zones = [][]tGen{{sample(0)}, {sample(0)}, {sample(0)}}
	_, _, err := LoadWithOptions(bytes.NewReader(bk.bytes()), LoadOptions{MaxRegions: 2})
	if !errors.Is(err, ErrFormat) {
		t.Errorf("err = %v, want ErrFormat", err)
	}
}

// A small file must not be able to ask for a large number of regions by
// pairing every preset zone with every zone of a shared instrument: 60
// presets and one instrument with 60 zones make 3600 regions out of about
// 1 KB of zone data. The default limits refuse that, and a file with a
// modest sharing of an instrument still loads.
func TestRegionLimitFollowsZoneData(t *testing.T) {
	shared := func(presets, zones int) tBank {
		bk := simpleBank(nil)
		bk.presets = nil
		for i := range presets {
			bk.presets = append(bk.presets, tPreset{name: "P", bank: 0, num: uint16(i), zones: [][]tGen{{inst(0)}}})
		}
		bk.insts[0].zones = nil
		for range zones {
			bk.insts[0].zones = append(bk.insts[0].zones, []tGen{sample(0)})
		}
		return bk
	}
	_, _, err := LoadWithOptions(bytes.NewReader(shared(60, 60).bytes()), LoadOptions{})
	if !errors.Is(err, ErrFormat) {
		t.Errorf("3600 regions from a few KB: err = %v, want ErrFormat", err)
	}
	_, info, err := LoadWithOptions(bytes.NewReader(shared(8, 8).bytes()), LoadOptions{})
	if err != nil || info.Regions != 64 {
		t.Errorf("8 presets sharing 8 zones: %d regions, err %v", info.Regions, err)
	}
}

// topChunks splits a file into its header and top-level chunks.
func topChunks(file []byte) [][]byte {
	out := [][]byte{file[:12]}
	for p := 12; p+8 <= len(file); {
		n := 8 + int(binary.LittleEndian.Uint32(file[p+4:]))
		n += n & 1
		out = append(out, file[p:p+n])
		p += n
	}
	return out
}

func patch32(t *testing.T, file []byte, id string, off int, v uint32) []byte {
	t.Helper()
	i := bytes.Index(file, []byte(id))
	if i < 0 {
		t.Fatalf("no %s chunk", id)
	}
	out := append([]byte{}, file...)
	binary.LittleEndian.PutUint32(out[i+off:], v)
	return out
}

func TestMalformed(t *testing.T) {
	good := simpleBank(nil).bytes()
	if _, err := Load(bytes.NewReader(good)); err != nil {
		t.Fatal(err)
	}
	parts := topChunks(good)
	join := func(order ...int) []byte {
		var b []byte
		for _, i := range order {
			b = append(b, parts[i]...)
		}
		return b
	}
	cases := map[string][]byte{
		"empty":             nil,
		"not riff":          append([]byte("RIFX"), good[4:]...),
		"not sfbk":          append(append([]byte{}, good[:8]...), append([]byte("WAVE"), good[12:]...)...),
		"pdta before sdta":  join(0, 1, 3, 2),
		"sdta before INFO":  join(0, 2, 1, 3),
		"pdta only":         join(0, 3),
		"missing pdta":      join(0, 1, 2),
		"version 4":         patch32(t, good, "ifil", 8, 4),
		"huge smpl size":    patch32(t, good, "smpl", 4, 0xfffffff0),
		"huge sdta size":    patch32(t, good, "sdta", -4, 0xfffffff0),
		"huge pdta size":    patch32(t, good, "pdta", -4, 0xffffffff),
		"phdr size":         patch32(t, good, "phdr", 4, 37),
		"phdr bag range":    patch32(t, good, "EOP", 24, 0x0fff),
		"short ifil":        patch32(t, good, "ifil", 4, 2),
		"list without type": patch32(t, good, "INFO", -4, 2),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := Load(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if !errors.Is(err, ErrFormat) {
				t.Errorf("err = %v, want ErrFormat", err)
			}
			if d := after.TotalAlloc - before.TotalAlloc; d > 32<<20 {
				t.Errorf("allocated %d bytes for a %d byte file", d, len(data))
			}
		})
	}
}

func TestTruncated(t *testing.T) {
	good := simpleBank([]tGen{g(genPan, 1)}).bytes()
	for n := range good {
		if _, err := Load(bytes.NewReader(good[:n])); !errors.Is(err, ErrFormat) {
			t.Fatalf("truncated to %d of %d bytes: err = %v", n, len(good), err)
		}
	}
}

func TestHostileSampleHeaders(t *testing.T) {
	bk := simpleBank(nil)
	raw := bk.bytes()
	// Point the one shdr far past the data.
	i := bytes.LastIndex(raw, []byte("ramp"))
	out := append([]byte{}, raw...)
	binary.LittleEndian.PutUint32(out[i+20:], 0xfffffff0)
	binary.LittleEndian.PutUint32(out[i+24:], 0xffffffff)
	wt, info, err := LoadWithOptions(bytes.NewReader(out), LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(wt.Samples[0].Data) != 0 || info.SkippedEmpty != 1 {
		t.Errorf("hostile header: %d frames, %+v", len(wt.Samples[0].Data), info)
	}
}

func FuzzLoad(f *testing.F) {
	f.Add(simpleBank(nil).bytes())
	bk := simpleBank([]tGen{g(genSampleModes, 1), g(genPan, 100), g(genInitialFilterFc, 5000)})
	bk.sm24 = true
	bk.insts[0].mods = [][]tMod{{{src: 0x0502, dest: genInitialAttenuation, amount: 960}}}
	f.Add(bk.bytes())
	f.Add(simpleBank(nil).bytes()[:200])
	f.Add(sf3Bank(tSample{name: "c", ogg: encodeOgg(f, 22050, 1500, 440), rate: 22050, pitch: 60, loopStart: 10, loopEnd: 1000}).bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		wt, info, err := LoadWithOptions(bytes.NewReader(data), LoadOptions{MaxRegions: 4096})
		if err != nil {
			if !errors.Is(err, ErrFormat) {
				t.Fatalf("error does not wrap ErrFormat: %v", err)
			}
			return
		}
		n := 0
		for _, p := range wt.Presets {
			for _, r := range p.Regions {
				n++
				if r.Sample < 0 || r.Sample >= len(wt.Samples) {
					t.Fatalf("sample index %d of %d", r.Sample, len(wt.Samples))
				}
				l := len(wt.Samples[r.Sample].Data)
				if r.Start < 0 || r.Start >= r.End || r.End > l {
					t.Fatalf("playback range %d-%d of %d frames", r.Start, r.End, l)
				}
				if r.Loop != synth.RegionLoopNone && (r.LoopStart < 0 || r.LoopStart >= r.LoopEnd || r.LoopEnd > l) {
					t.Fatalf("loop %d-%d of %d frames", r.LoopStart, r.LoopEnd, l)
				}
				if r.KeyLo > r.KeyHi || r.KeyHi > 127 || r.VelLo > r.VelHi || r.VelHi > 127 {
					t.Fatalf("ranges %+v", r)
				}
				if r.ScaleTuning < 0 || r.Attenuation < 0 || r.Pan < -1 || r.Pan > 1 {
					t.Fatalf("out of range region %+v", r)
				}
			}
		}
		if n != info.Regions {
			t.Fatalf("Regions = %d, counted %d", info.Regions, n)
		}
	})
}
