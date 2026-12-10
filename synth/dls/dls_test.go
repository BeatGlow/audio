package dls

import (
	"bytes"
	"errors"
	"math"
	"os"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

func mustLoad(t *testing.T, d tDLS) (*synth.Wavetable, Info) {
	t.Helper()
	wt, info, err := LoadWithOptions(bytes.NewReader(d.bytes()), LoadOptions{})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return wt, info
}

// first loads a bank and returns the first region of the first preset.
func first(t *testing.T, d tDLS) synth.Region {
	t.Helper()
	wt, _ := mustLoad(t, d)
	if len(wt.Presets) == 0 || len(wt.Presets[0].Regions) == 0 {
		t.Fatalf("no region: %+v", wt.Presets)
	}
	return wt.Presets[0].Regions[0]
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9*math.Max(1, math.Abs(want)) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestMinimalBank(t *testing.T) {
	d := simple(nil)
	d.ins[0].regions[0].conns = nil
	wt, info := mustLoad(t, d)
	if wt.Name != "test bank" || info.Name != "test bank" || info.Copyright != "test copyright" || info.Comment != "a comment" {
		t.Errorf("names: %q %+v", wt.Name, info)
	}
	if info.VersionMajor != 1 || info.VersionMinor != 1 {
		t.Errorf("version %d.%d", info.VersionMajor, info.VersionMinor)
	}
	if info.Instruments != 1 || info.Waves != 1 || info.Regions != 1 || info.IgnoredConnections != 0 {
		t.Errorf("counts: %+v", info)
	}
	if len(wt.Presets) != 1 || wt.Presets[0].Name != "Piano" || wt.Presets[0].Bank != 0 || wt.Presets[0].Program != 5 {
		t.Fatalf("presets: %+v", wt.Presets)
	}
	s := wt.Samples[0]
	if s.Name != "ramp" || s.RateHz != 22050 || len(s.Data) != 6 {
		t.Errorf("sample: %q %d %d", s.Name, s.RateHz, len(s.Data))
	}
	if s.Data[0] != -3000.0/32768 || s.Data[5] != 5000.0/32768 {
		t.Errorf("sample data %v", s.Data)
	}
	r := wt.Presets[0].Regions[0]
	// The specification defaults: no envelope times, full sustain, a 5 Hz
	// LFO after 10 ms, and no filter.
	want := synth.Region{
		KeyHi: 127, VelHi: 127, RootKey: 60, ScaleTuning: 100, FixedKey: -1, FixedVelocity: -1, NoDefaultVelocityFilter: true,
		End:                6,
		ModulationEnvelope: synth.DAHDSR{Sustain: 1},
		ModulationLFO:      synth.LFO{Delay: r.ModulationLFO.Delay, Frequency: r.ModulationLFO.Frequency},
		VibratoLFO:         synth.LFO{Delay: r.VibratoLFO.Delay, Frequency: r.VibratoLFO.Frequency},
		// The DLS Level 2.2 defaults that differ from the engine's (Tables
		// 5 and 6): the CC 91 and CC 93 sends are 100% against the engine's
		// 20%, and the mod wheel adds no vibrato against the engine's 50 cents.
		Modulators: []synth.Modulator{
			{Source: synth.ModInput{Source: synth.ModSourceCC, CC: 91}, Dest: synth.ModDestReverbSend, Amount: 0.8},
			{Source: synth.ModInput{Source: synth.ModSourceCC, CC: 93}, Dest: synth.ModDestChorusSend, Amount: 0.8},
			{AmountSource: synth.ModInput{Source: synth.ModSourceCC, CC: 1}, Dest: synth.ModDestVibLFOToPitch, Amount: -50},
		},
	}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("region\n got %+v\nwant %+v", r, want)
	}
	near(t, "LFO Hz", r.ModulationLFO.Frequency, 5)
	near(t, "LFO delay", r.ModulationLFO.Delay, 0.01)
	near(t, "vibrato Hz", r.VibratoLFO.Frequency, 5)
	near(t, "vibrato delay", r.VibratoLFO.Delay, 0.01)
}

func TestBankMapping(t *testing.T) {
	cases := []struct {
		bank uint32
		want uint16
	}{
		{0, 0},
		{1 << 8, 1},           // MSB 1.
		{5 << 8, 5},           // MSB 5.
		{5<<8 | 3, 5*128 + 3}, // MSB and LSB.
		{3, 0},                // LSB alone is ignored.
		{127<<8 | 127, 127*128 + 127},
		{insDrums, synth.DrumBank}, // kit, MSB and LSB zero.
		{insDrums | 7<<8 | 2, synth.DrumBank},
	}
	for _, c := range cases {
		if got := presetBank(c.bank); got != c.want {
			t.Errorf("presetBank(%#x) = %d, want %d", c.bank, got, c.want)
		}
	}
}

func TestPresetsSortedAndDrums(t *testing.T) {
	d := simple(nil)
	mk := func(name string, bank, prog uint32) tIns {
		in := d.ins[0]
		in.name, in.bank, in.program = name, bank, prog
		return in
	}
	d.ins = []tIns{
		mk("drums", insDrums, 3),
		mk("var1", 1<<8, 4),
		mk("piano", 0, 1),
		mk("high", 0, 200), // programs clamp to 127.
	}
	wt, _ := mustLoad(t, d)
	var got []string
	for _, p := range wt.Presets {
		got = append(got, p.Name)
	}
	want := []string{"piano", "high", "var1", "drums"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
	if p := wt.Presets[3]; p.Bank != synth.DrumBank || p.Program != 3 {
		t.Errorf("drum preset %+v", p)
	}
	if p := wt.Presets[1]; p.Program != 127 {
		t.Errorf("program %d", p.Program)
	}
}

func TestEnvelopeConversion(t *testing.T) {
	r := first(t, simple(tc(
		c(srcNone, dstEG1Delay, sc(-1200)),
		c(srcNone, dstEG1Attack, sc(1200)),
		c(srcNone, dstEG1Hold, sc(0)),
		c(srcNone, dstEG1Decay, sc(0)),
		c(srcNone, dstEG1Rel, sc(1200)),
		c(srcNone, dstEG1Sus, sc(250)),
		c(srcNone, dstEG2Delay, sc(1200)),
		c(srcNone, dstEG2Attack, sc(-2400)),
		c(srcNone, dstEG2Hold, sc(2400)),
		c(srcNone, dstEG2Decay, sc(1200)),
		c(srcNone, dstEG2Rel, sc(0)),
		c(srcNone, dstEG2Sus, sc(250)),
	)))
	v := r.VolumeEnvelope
	near(t, "EG1 delay", v.Delay, 0.5)
	near(t, "EG1 attack", v.Attack, 2)
	near(t, "EG1 hold", v.Hold, 1)
	// Decay and release take 100/96 as long: the same dB per second.
	near(t, "EG1 decay", v.Decay, 100.0/96)
	near(t, "EG1 release", v.Release, 2*100.0/96)
	near(t, "EG1 sustain", v.Sustain, 96*0.75)
	m := r.ModulationEnvelope
	near(t, "EG2 delay", m.Delay, 2)
	near(t, "EG2 attack", m.Attack, 0.25)
	near(t, "EG2 hold", m.Hold, 4)
	near(t, "EG2 decay", m.Decay, 2)
	near(t, "EG2 release", m.Release, 1)
	near(t, "EG2 sustain", m.Sustain, 0.25)
}

func TestNoTimeSentinel(t *testing.T) {
	r := first(t, simple(tc(
		c(srcNone, dstEG1Attack, math.MinInt32),
		c(srcNone, dstEG1Rel, sc(-1200)),
	)))
	if r.VolumeEnvelope.Attack != 0 {
		t.Errorf("attack %v, want 0", r.VolumeEnvelope.Attack)
	}
	near(t, "release", r.VolumeEnvelope.Release, 0.5*100/96)
}

func TestSustainExtremes(t *testing.T) {
	r := first(t, simple(tc(c(srcNone, dstEG1Sus, sc(0)), c(srcNone, dstEG2Sus, sc(5000)))))
	near(t, "EG1 sustain 0", r.VolumeEnvelope.Sustain, 96)
	near(t, "EG2 sustain clamped", r.ModulationEnvelope.Sustain, 1)
	r = first(t, simple(tc(c(srcNone, dstEG1Sus, sc(1000)))))
	near(t, "EG1 sustain 100%", r.VolumeEnvelope.Sustain, 0)
}

func TestTimeLimit(t *testing.T) {
	r := first(t, simple(tc(c(srcNone, dstEG1Attack, sc(30000)))))
	near(t, "attack", r.VolumeEnvelope.Attack, math.Exp2(8000.0/1200))
}

func TestPitchGainPanSends(t *testing.T) {
	d := simple(tc(
		c(srcNone, dstPitch, sc(150)),
		c(srcNone, dstGain, gainSc(6)),
		c(srcNone, dstPan, sc(250)),
		c(srcNone, dstReverb, sc(500)),
		c(srcNone, dstChorus, sc(2000)),
	))
	d.waves[0].wsmp = &tWsmp{unity: 72, tune: -10, gain: gainSc(1.5)}
	r := first(t, d)
	if r.RootKey != 72 {
		t.Errorf("root %d", r.RootKey)
	}
	near(t, "tune", r.Tune, 140)
	near(t, "attenuation", r.Attenuation, 4.5)
	near(t, "pan", r.Pan, 0.5)
	near(t, "reverb", r.ReverbSend, 0.5)
	near(t, "chorus", r.ChorusSend, 1)
}

func TestWsmpGainFloor(t *testing.T) {
	d := simple(nil)
	d.waves[0].wsmp = &tWsmp{unity: 60, gain: gainSc(12)}
	if r := first(t, d); r.Attenuation != 0 {
		t.Errorf("attenuation %v, want 0", r.Attenuation)
	}
}

func TestFilter(t *testing.T) {
	r := first(t, simple(tc(
		c(srcNone, dstCutoff, sc(6900)),
		c(srcNone, dstQ, sc(20)),
	)))
	near(t, "cutoff", r.FilterCutoff, 440)
	// 0.1 dB units, tag W: a 1 kHz sine two octaves below a 4 kHz cutoff
	// with lScale 100 drops by 4.37 dB in Apple DLSMusicDevice (weight 2)
	// and 4.52 dB in FluidSynth and SpessaSynth (1 each), half of 10 dB as
	// FilterResonanceSF2 does; 1.5 dB units would give 150 dB.
	near(t, "Q", r.FilterQ, 2)
	if r.FilterResonance != synth.FilterResonanceSF2 {
		t.Errorf("resonance mode %v, want FilterResonanceSF2", r.FilterResonance)
	}

	// The open default and 20 kHz mean an open filter; the resonance is
	// kept for a sweep.
	r = first(t, simple(tc(c(srcNone, dstCutoff, math.MaxInt32), c(srcNone, dstQ, sc(10)))))
	if r.FilterCutoff != 0 || r.FilterQ != 1 {
		t.Errorf("open filter %v %v", r.FilterCutoff, r.FilterQ)
	}
	r = first(t, simple(tc(c(srcNone, dstCutoff, sc(100)))))
	near(t, "cutoff floor", r.FilterCutoff, absHz(1500))
}

func TestModulation(t *testing.T) {
	r := first(t, simple(tc(
		c(srcNone, dstLFOFreq, sc(3600)),
		c(srcNone, dstLFODelay, sc(1200)),
		c(srcNone, dstVibFreq, sc(2400)),
		c(srcNone, dstVibDelay, sc(2400)),
		c(srcLFO, dstPitch, sc(50)),
		c(srcLFO, dstGain, gainSc(3)),
		c(srcLFO, dstCutoff, sc(600)),
		c(srcVibrato, dstPitch, sc(25)),
		c(srcEG2, dstPitch, sc(1200)),
		c(srcEG2, dstCutoff, sc(2400)),
	)))
	near(t, "LFO Hz", r.ModulationLFO.Frequency, absHz(3600))
	near(t, "LFO Hz exact", r.ModulationLFO.Frequency, 8.175798915643707*8)
	near(t, "LFO delay", r.ModulationLFO.Delay, 2)
	near(t, "vibrato Hz", r.VibratoLFO.Frequency, 8.175798915643707*4)
	near(t, "vibrato delay", r.VibratoLFO.Delay, 4)
	near(t, "LFO pitch", r.ModLFOToPitch, 50)
	near(t, "LFO volume", r.ModLFOToVolume, -3)
	near(t, "LFO filter", r.ModLFOToFilter, 600)
	near(t, "vibrato pitch", r.VibLFOToPitch, 25)
	near(t, "EG2 pitch", r.ModEnvToPitch, 1200)
	near(t, "EG2 filter", r.ModEnvToFilter, 2400)
}

func TestSourceTransforms(t *testing.T) {
	// An inverted LFO flips the sign; an inverted unipolar EG2 is
	// scale*(1-x): the constant part moves to the base pitch.
	r := first(t, simple(tc(
		tConn{src: srcLFO, dst: dstPitch, trans: 1 << 14, scale: sc(50)}, // source invert, DLS 2.2 section 1.6.
		tConn{src: srcEG2, dst: dstPitch, trans: transInvert, scale: sc(1200)},
		tConn{src: srcEG2, dst: dstCutoff, trans: transBipolar, scale: sc(1000)},
		c(srcNone, dstCutoff, sc(6900)),
	)))
	near(t, "LFO pitch", r.ModLFOToPitch, -50)
	near(t, "EG2 pitch", r.ModEnvToPitch, -1200)
	near(t, "tune", r.Tune, 1200)
	// The bipolar EG2 is 1000*(2x-1): 2000 swing and -1000 base.
	near(t, "EG2 filter", r.ModEnvToFilter, 2000)
	near(t, "cutoff", r.FilterCutoff, absHz(5900))
}

func TestKeyScaling(t *testing.T) {
	r := first(t, simple(tc(
		c(srcKey, dstEG1Decay, sc(1280)),
		c(srcNone, dstEG1Decay, sc(0)),
		c(srcKey, dstEG1Hold, sc(-640)),
		c(srcNone, dstEG1Hold, sc(1200)),
		c(srcKey, dstEG2Decay, sc(128)),
		c(srcKey, dstEG2Hold, sc(256)),
		c(srcKey, dstPitch, sc(6400)),
	)))
	// 10 time cents per key, centered on key 60 with 600 added there.
	near(t, "key to decay", r.KeyToVolDecay, -10)
	near(t, "decay at 60", r.VolumeEnvelope.Decay, math.Exp2(0.5)*100/96)
	near(t, "key to hold", r.KeyToVolHold, 5)
	near(t, "hold at 60", r.VolumeEnvelope.Hold, math.Exp2((1200-640*60.0/128)/1200))
	near(t, "key to mod decay", r.KeyToModDecay, -1)
	near(t, "mod decay at 60", r.ModulationEnvelope.Decay, 0) // no base time: stays zero.
	near(t, "key to mod hold", r.KeyToModHold, -2)
	near(t, "scale tuning", r.ScaleTuning, 50)
}

func TestIgnoredConnections(t *testing.T) {
	_, info := mustLoad(t, simple(tc(
		tConn{src: srcLFO, ctl: srcCC0 + 1, dst: dstPitch, scale: sc(50)},      // default mod wheel vibrato: no effect.
		tConn{src: srcVelocity, dst: dstGain, trans: 1, scale: 62914560},       // default velocity curve: not counted.
		tConn{src: srcVelocity, dst: dstCutoff, scale: sc(-2400)},              // velocity to cutoff: a modulator.
		tConn{src: srcEG2, dst: dstPitch, trans: 2 << 10, scale: sc(100)},      // convex EG2 source curve: a modulator.
		tConn{src: 0x0004, dst: dstCutoff, scale: sc(100)},                     // EG1 as a source: a modulator.
		tConn{src: srcNone, dst: 0x020d, scale: sc(0)},                         // EG1 shutdown time: ignored.
		tConn{src: srcKey, dst: dstKeyNumber, scale: sc(100)},                  // key number destination: ignored.
		tConn{src: srcVelocity, dst: 0x0012, scale: sc(100)},                   // multichannel destination: ignored.
		tConn{src: 0x0101, dst: dstPitch, scale: sc(100)},                      // RPN 1: ignored.
		tConn{src: srcVelocity, dst: dstLFODelay, scale: sc(100)},              // LFO delay from a source: ignored.
		tConn{src: srcVelocity, dst: dstCutoff, trans: 5, scale: sc(100)},      // unknown output transform: ignored.
		tConn{src: srcVelocity, dst: dstCutoff, trans: 4 << 10, scale: sc(10)}, // unknown source transform: ignored.
		c(srcNone, dstPitch, sc(10)),                                           // applied.
	)))
	if info.IgnoredConnections != 7 {
		t.Errorf("ignored %d, want 7", info.IgnoredConnections)
	}
}

func cc(n uint16) uint16 { return srcCC0 + n }

func TestModulatorConversion(t *testing.T) {
	vel := synth.ModInput{Source: synth.ModSourceVelocity}
	ccIn := func(n uint8) synth.ModInput { return synth.ModInput{Source: synth.ModSourceCC, CC: n} }
	tests := []struct {
		name  string
		conns []tConn
		want  []synth.Modulator
	}{
		{"CC 74 to cutoff", tc(tConn{src: cc(74), dst: dstCutoff, scale: sc(2400)}),
			[]synth.Modulator{{Source: ccIn(74), Dest: synth.ModDestFilterCutoff, Amount: 2400}}},
		{"velocity to cutoff", tc(tConn{src: srcVelocity, dst: dstCutoff, scale: sc(-2400)}),
			[]synth.Modulator{{Source: vel, Dest: synth.ModDestFilterCutoff, Amount: -2400}}},
		{"velocity to attack", tc(tConn{src: srcVelocity, dst: dstEG1Attack, scale: sc(-1200)}),
			[]synth.Modulator{{Source: vel, Dest: synth.ModDestVolAttack, Amount: -1200}}},
		{"CC to gain in dB", tc(tConn{src: cc(20), dst: dstGain, scale: gainSc(12)}),
			[]synth.Modulator{{Source: ccIn(20), Dest: synth.ModDestAttenuation, Amount: 12}}},
		{"CC to pan", tc(tConn{src: cc(21), dst: dstPan, scale: sc(250)}),
			[]synth.Modulator{{Source: ccIn(21), Dest: synth.ModDestPan, Amount: 0.5}}},
		{"CC to send, Q, sustain", tc(
			tConn{src: cc(22), dst: dstReverb, scale: sc(500)},
			tConn{src: cc(22), dst: dstQ, scale: sc(10)},
			tConn{src: cc(22), dst: dstEG1Sus, scale: sc(500)},
			tConn{src: cc(22), dst: dstEG2Sus, scale: sc(500)},
		), []synth.Modulator{
			{Source: ccIn(22), Dest: synth.ModDestReverbSend, Amount: 0.5},
			{Source: ccIn(22), Dest: synth.ModDestFilterQ, Amount: 1},
			{Source: ccIn(22), Dest: synth.ModDestVolSustain, Amount: -48},
			{Source: ccIn(22), Dest: synth.ModDestModSustain, Amount: 0.5},
		}},
		{"key to cutoff", tc(tConn{src: srcKey, dst: dstCutoff, scale: sc(1280)}),
			[]synth.Modulator{{Source: synth.ModInput{Source: synth.ModSourceKey}, Dest: synth.ModDestFilterCutoff, Amount: 1280 * 127.0 / 128}}},
		{"pressures and pitch wheel", tc(
			tConn{src: srcChanPressure, dst: dstPitch, scale: sc(10)},
			tConn{src: srcPolyPressure, dst: dstPitch, scale: sc(20)},
			tConn{src: srcPitchWheel, dst: dstCutoff, scale: sc(30), trans: transBipolar},
		), []synth.Modulator{
			{Source: synth.ModInput{Source: synth.ModSourceChannelPressure}, Dest: synth.ModDestPitch, Amount: 10},
			{Source: synth.ModInput{Source: synth.ModSourcePolyPressure}, Dest: synth.ModDestPitch, Amount: 20},
			{Source: synth.ModInput{Source: synth.ModSourcePitchWheel, Bipolar: true}, Dest: synth.ModDestFilterCutoff, Amount: 30},
		}},
		{"source and control transforms", tc(
			tConn{src: srcVelocity, ctl: cc(1), dst: dstPitch, scale: sc(100),
				trans: shapeConcave<<srcShift | transInvert | shapeConvex<<ctlShift | ctlBipolar},
		), []synth.Modulator{{
			Source:       synth.ModInput{Source: synth.ModSourceVelocity, Curve: synth.ModCurveConcave, Negative: true},
			AmountSource: synth.ModInput{Source: synth.ModSourceCC, CC: 1, Curve: synth.ModCurveConvex, Bipolar: true},
			Dest:         synth.ModDestPitch, Amount: 100,
		}}},
		{"switch and bipolar", tc(
			tConn{src: cc(64), dst: dstPitch, scale: sc(5), trans: shapeSwitch<<srcShift | transBipolar},
			tConn{src: cc(65), ctl: cc(66), dst: dstPitch, scale: sc(6), trans: shapeConvex<<srcShift | shapeSwitch<<ctlShift | ctlInvert},
		), []synth.Modulator{
			{Source: synth.ModInput{Source: synth.ModSourceCC, CC: 64, Curve: synth.ModCurveSwitch, Bipolar: true}, Dest: synth.ModDestPitch, Amount: 5},
			{Source: synth.ModInput{Source: synth.ModSourceCC, CC: 65, Curve: synth.ModCurveConvex},
				AmountSource: synth.ModInput{Source: synth.ModSourceCC, CC: 66, Curve: synth.ModCurveSwitch, Negative: true},
				Dest:         synth.ModDestPitch, Amount: 6},
		}},
		{"control on a constant", tc(tConn{ctl: cc(2), dst: dstCutoff, scale: sc(300)}),
			[]synth.Modulator{{AmountSource: ccIn(2), Dest: synth.ModDestFilterCutoff, Amount: 300}}},
		{"mod wheel LFO depth", tc(tConn{src: srcLFO, ctl: cc(1), dst: dstPitch, scale: sc(100)}),
			// The engine has no mod wheel to mod LFO default; DLS has 0 cents.
			[]synth.Modulator{{AmountSource: ccIn(1), Dest: synth.ModDestModLFOToPitch, Amount: 100}}},
		{"mod wheel vibrato depth", tc(tConn{src: srcVibrato, ctl: cc(1), dst: dstPitch, scale: sc(80)}),
			[]synth.Modulator{{AmountSource: ccIn(1), Dest: synth.ModDestVibLFOToPitch, Amount: 30}}},
		// 0 cents is the DLS default; it cancels the engine's 50 cents
		// with the same modulator as the implied default.
		{"mod wheel LFO off", tc(tConn{src: srcVibrato, ctl: cc(1), dst: dstPitch, scale: sc(0)}), nil},
		{"pressure LFO depth", tc(
			tConn{src: srcLFO, ctl: srcChanPressure, dst: dstGain, scale: gainSc(3)},
			tConn{src: srcLFO, ctl: cc(2), dst: dstCutoff, scale: sc(600), trans: transInvert},
		), []synth.Modulator{
			{AmountSource: synth.ModInput{Source: synth.ModSourceChannelPressure}, Dest: synth.ModDestModLFOToVolume, Amount: -3},
			{AmountSource: ccIn(2), Dest: synth.ModDestModLFOToFilter, Amount: -600},
		}},
		{"EG2 depth by controller", tc(tConn{src: srcEG2, ctl: cc(3), dst: dstCutoff, scale: sc(1200)}),
			[]synth.Modulator{{AmountSource: ccIn(3), Dest: synth.ModDestModEnvToFilter, Amount: 1200}}},
		{"output transform table", tc(tConn{src: srcVelocity, dst: dstCutoff, scale: sc(1000), trans: shapeSwitch}),
			nil}, // checked below.
		{"default velocity", tc(tConn{src: srcVelocity, dst: dstGain, trans: shapeConcave<<srcShift | transInvert, scale: gainSc(96)}), nil},
		{"default velocity, DLS 1 form", tc(tConn{src: srcVelocity, dst: dstGain, trans: shapeConcave, scale: gainSc(96)}), nil},
		{"default CC 7 and 11", tc(
			tConn{src: cc(7), dst: dstGain, trans: shapeConcave<<srcShift | transInvert, scale: gainSc(96)},
			tConn{src: cc(11), dst: dstGain, trans: shapeConcave, scale: gainSc(96)},
		), nil},
		{"default CC 10, 91, 93", tc(
			tConn{src: cc(10), dst: dstPan, trans: transBipolar, scale: sc(508)},
			tConn{src: cc(91), dst: dstReverb, scale: sc(1000)},
			tConn{src: cc(93), dst: dstChorus, scale: sc(1000)},
		), nil},
		{"default pitch wheel", tc(tConn{src: srcPitchWheel, ctl: srcRPN0, dst: dstPitch, trans: transBipolar, scale: sc(12800)}), nil},
		{"default mod wheel", tc(
			tConn{src: srcLFO, ctl: cc(1), dst: dstPitch, scale: sc(0)},
			tConn{src: srcVibrato, ctl: cc(1), dst: dstPitch, scale: sc(0)},
		), nil},
		{"CC 7 less range", tc(tConn{src: cc(7), dst: dstGain, trans: shapeConcave<<srcShift | transInvert, scale: gainSc(48)}),
			[]synth.Modulator{{Source: synth.ModInput{Source: synth.ModSourceCC, CC: 7, Curve: synth.ModCurveConcave, Negative: true}, Dest: synth.ModDestAttenuation, Amount: -48}}},
		{"reverb send changed", tc(tConn{src: cc(91), dst: dstReverb, scale: sc(500)}),
			// 50% against the engine's 20%.
			[]synth.Modulator{{Source: ccIn(91), Dest: synth.ModDestReverbSend, Amount: 0.3}}},
		{"CC 11 linear replaces the curve", tc(tConn{src: cc(11), dst: dstGain, scale: gainSc(40)}), []synth.Modulator{
			{Source: synth.ModInput{Source: synth.ModSourceCC, CC: 11, Curve: synth.ModCurveConcave, Negative: true}, Dest: synth.ModDestAttenuation, Amount: -96},
			{Source: ccIn(11), Dest: synth.ModDestAttenuation, Amount: 40},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := first(t, simple(tt.conns))
			if tt.name == "output transform table" {
				if len(explicit(r)) != 1 || len(explicit(r)[0].Source.Table) != 128 {
					t.Fatalf("modulators %+v", explicit(r))
				}
				tab := explicit(r)[0].Source.Table
				if tab[63] != 0 || tab[64] != 1 || explicit(r)[0].Source.Source != synth.ModSourceVelocity {
					t.Errorf("table %v", tab[62:66])
				}
				return
			}
			if !reflect.DeepEqual(explicit(r), tt.want) {
				t.Errorf("modulators\n got %+v\nwant %+v", explicit(r), tt.want)
			}
			if r.NoDefaultVelocity {
				t.Error("NoDefaultVelocity set")
			}
		})
	}
}

func TestEnvelopeAndLFOSources(t *testing.T) {
	ccIn := func(n uint8) synth.ModInput { return synth.ModInput{Source: synth.ModSourceCC, CC: n} }
	in := func(s synth.ModSource) synth.ModInput { return synth.ModInput{Source: s} }
	tests := []struct {
		name  string
		conns []tConn
		want  []synth.Modulator
	}{
		{"LFO to pan", tc(c(srcLFO, dstPan, sc(100))),
			[]synth.Modulator{{Source: in(synth.ModSourceModLFO), Dest: synth.ModDestPan, Amount: 100.0 / 500}}},
		{"LFO to Q inverted", tc(tConn{src: srcLFO, dst: dstQ, trans: transInvert, scale: sc(10)}),
			[]synth.Modulator{{Source: synth.ModInput{Source: synth.ModSourceModLFO, Negative: true}, Dest: synth.ModDestFilterQ, Amount: 1}}},
		{"LFO bipolar flag has no effect", tc(tConn{src: srcLFO, dst: dstReverb, trans: transBipolar, scale: sc(500)}),
			[]synth.Modulator{{Source: in(synth.ModSourceModLFO), Dest: synth.ModDestReverbSend, Amount: 0.5}}},
		{"vibrato to chorus", tc(c(srcVibrato, dstChorus, sc(200))),
			[]synth.Modulator{{Source: in(synth.ModSourceVibLFO), Dest: synth.ModDestChorusSend, Amount: 0.2}}},
		{"LFO to pitch with a curve", tc(tConn{src: srcLFO, dst: dstPitch, trans: shapeConvex << srcShift, scale: sc(50)}),
			[]synth.Modulator{{Source: synth.ModInput{Source: synth.ModSourceModLFO, Curve: synth.ModCurveConvex}, Dest: synth.ModDestPitch, Amount: 50}}},
		{"LFO to pan by a controller", tc(tConn{src: srcLFO, ctl: cc(1), dst: dstPan, scale: sc(250)}),
			[]synth.Modulator{{Source: in(synth.ModSourceModLFO), AmountSource: ccIn(1), Dest: synth.ModDestPan, Amount: 0.5}}},
		{"EG2 to gain", tc(c(srcEG2, dstGain, gainSc(6))),
			[]synth.Modulator{{Source: in(synth.ModSourceModEnv), Dest: synth.ModDestAttenuation, Amount: 6}}},
		{"EG2 to pan", tc(c(srcEG2, dstPan, sc(500))),
			[]synth.Modulator{{Source: in(synth.ModSourceModEnv), Dest: synth.ModDestPan, Amount: 1}}},
		{"inverted bipolar EG2 to pitch by a controller", tc(tConn{src: srcEG2, ctl: cc(3), dst: dstPitch, trans: transInvert | transBipolar, scale: sc(100)}),
			[]synth.Modulator{{Source: synth.ModInput{Source: synth.ModSourceModEnv, Bipolar: true, Negative: true}, AmountSource: ccIn(3), Dest: synth.ModDestPitch, Amount: 100}}},
		{"EG2 to cutoff, concave", tc(tConn{src: srcEG2, dst: dstCutoff, trans: shapeConcave << srcShift, scale: sc(1200)}),
			[]synth.Modulator{{Source: synth.ModInput{Source: synth.ModSourceModEnv, Curve: synth.ModCurveConcave}, Dest: synth.ModDestFilterCutoff, Amount: 1200}}},
		{"EG2 to gain by a controller", tc(tConn{src: srcEG2, ctl: cc(2), dst: dstGain, scale: gainSc(3)}),
			[]synth.Modulator{{Source: in(synth.ModSourceModEnv), AmountSource: ccIn(2), Dest: synth.ModDestAttenuation, Amount: 3}}},
		{"EG1 to cutoff", tc(c(srcEG1, dstCutoff, sc(-1200))),
			[]synth.Modulator{{Source: in(synth.ModSourceVolEnv), Dest: synth.ModDestFilterCutoff, Amount: -1200}}},
		{"EG1 to pitch, inverted", tc(tConn{src: srcEG1, dst: dstPitch, trans: transInvert, scale: sc(100)}),
			[]synth.Modulator{{Source: synth.ModInput{Source: synth.ModSourceVolEnv, Negative: true}, Dest: synth.ModDestPitch, Amount: 100}}},
		{"EG1 as a control", tc(tConn{src: cc(1), ctl: srcEG1, dst: dstPitch, scale: sc(10)}),
			[]synth.Modulator{{Source: ccIn(1), AmountSource: in(synth.ModSourceVolEnv), Dest: synth.ModDestPitch, Amount: 10}}},
		{"LFO as a control", tc(tConn{src: srcVelocity, ctl: srcVibrato, dst: dstCutoff, trans: ctlInvert | ctlBipolar, scale: sc(10)}),
			[]synth.Modulator{{Source: in(synth.ModSourceVelocity), AmountSource: synth.ModInput{Source: synth.ModSourceVibLFO, Negative: true}, Dest: synth.ModDestFilterCutoff, Amount: 10}}},
		// Unchanged: depth fields and the engine's envelope.
		{"EG1 to gain at 96 dB is the engine envelope", tc(c(srcEG1, dstGain, gainSc(96))), nil},
		{"vibrato by the mod wheel stays a depth", tc(tConn{src: srcVibrato, ctl: cc(1), dst: dstPitch, scale: sc(80)}),
			[]synth.Modulator{{AmountSource: ccIn(1), Dest: synth.ModDestVibLFOToPitch, Amount: 30}}},
		{"fixed connections have no modulator", tc(
			c(srcLFO, dstPitch, sc(50)), c(srcVibrato, dstPitch, sc(25)),
			c(srcEG2, dstCutoff, sc(100)), c(srcLFO, dstGain, gainSc(3))), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := first(t, simple(tt.conns))
			if !reflect.DeepEqual(explicit(r), tt.want) {
				t.Errorf("modulators\n got %+v\nwant %+v", explicit(r), tt.want)
			}
		})
	}
}

func TestEG1ToGain(t *testing.T) {
	for _, tt := range []struct {
		name string
		c    tConn
	}{
		{"48 dB", c(srcEG1, dstGain, gainSc(48))},
		{"inverted", tConn{src: srcEG1, dst: dstGain, trans: transInvert, scale: gainSc(96)}},
		{"bipolar", tConn{src: srcEG1, dst: dstGain, trans: transBipolar, scale: gainSc(96)}},
		{"concave", tConn{src: srcEG1, dst: dstGain, trans: shapeConcave << srcShift, scale: gainSc(96)}},
		{"by a controller", tConn{src: srcEG1, ctl: cc(2), dst: dstGain, scale: gainSc(96)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := simple(tc(tt.c))
			r := first(t, d)
			if len(explicit(r)) != 0 {
				t.Errorf("modulators %+v", explicit(r))
			}
			if _, info := mustLoad(t, d); info.IgnoredConnections != 1 {
				t.Errorf("ignored %d, want 1", info.IgnoredConnections)
			}
		})
	}
	_, info := mustLoad(t, simple(tc(c(srcEG1, dstGain, gainSc(96)))))
	if info.IgnoredConnections != 0 {
		t.Errorf("engine envelope ignored %d, want 0", info.IgnoredConnections)
	}
}

func TestVelocityCurve(t *testing.T) {
	r := first(t, simple(tc(tConn{src: srcVelocity, dst: dstGain, trans: shapeConvex << srcShift, scale: gainSc(60)})))
	want := []synth.Modulator{{
		Source: synth.ModInput{Source: synth.ModSourceVelocity, Curve: synth.ModCurveConvex},
		Dest:   synth.ModDestAttenuation, Amount: 60,
	}}
	if !r.NoDefaultVelocity || !reflect.DeepEqual(explicit(r), want) {
		t.Errorf("NoDefaultVelocity %v modulators %+v", r.NoDefaultVelocity, explicit(r))
	}
	// The same curve with a different range also replaces the default.
	r = first(t, simple(tc(tConn{src: srcVelocity, dst: dstGain, trans: shapeConcave<<srcShift | transInvert, scale: gainSc(48)})))
	if !r.NoDefaultVelocity || len(explicit(r)) != 1 || explicit(r)[0].Amount != 48 {
		t.Errorf("NoDefaultVelocity %v modulators %+v", r.NoDefaultVelocity, explicit(r))
	}
	// The default does not.
	r = first(t, simple(tc(tConn{src: srcVelocity, dst: dstGain, trans: shapeConcave, scale: gainSc(96)})))
	if r.NoDefaultVelocity || len(explicit(r)) != 0 {
		t.Errorf("default: NoDefaultVelocity %v modulators %+v", r.NoDefaultVelocity, explicit(r))
	}
}

func TestModulatorOverride(t *testing.T) {
	// A region connection replaces the instrument's with the same key.
	d := simple(nil)
	d.ins[0].conns = tc(tConn{src: cc(74), dst: dstCutoff, scale: sc(1000)})
	d.ins[0].regions[0].conns = tc(tConn{src: cc(74), dst: dstCutoff, scale: sc(500)})
	r := first(t, d)
	if len(explicit(r)) != 1 || explicit(r)[0].Amount != 500 {
		t.Errorf("modulators %+v", explicit(r))
	}
}

func TestRegionOverridesInstrument(t *testing.T) {
	d := simple(nil)
	d.ins[0].conns = tc(
		c(srcNone, dstEG1Attack, sc(0)),
		c(srcNone, dstEG1Rel, sc(1200)),
		c(srcNone, dstPitch, sc(100)),
	)
	own := newRegion(0)
	own.keyLo, own.keyHi = 10, 20
	own.conns = tc(c(srcNone, dstEG1Attack, sc(1200)), c(srcNone, dstPan, sc(500)))
	plain := newRegion(0)
	plain.keyLo, plain.keyHi = 30, 40
	d.ins[0].regions = []tRegion{own, plain}
	wt, _ := mustLoad(t, d)
	a, b := wt.Presets[0].Regions[0], wt.Presets[0].Regions[1]
	// The region's own attack replaces the instrument's, the rest stays.
	near(t, "own attack", a.VolumeEnvelope.Attack, 2)
	near(t, "own release", a.VolumeEnvelope.Release, 2*100.0/96)
	near(t, "own tune", a.Tune, 100)
	near(t, "own pan", a.Pan, 1)
	near(t, "inherited attack", b.VolumeEnvelope.Attack, 1)
	near(t, "inherited release", b.VolumeEnvelope.Release, 2*100.0/96)
	near(t, "inherited pan", b.Pan, 0)
	if a.KeyLo != 10 || a.KeyHi != 20 || b.KeyLo != 30 || b.KeyHi != 40 {
		t.Errorf("ranges %+v %+v", a, b)
	}
}

func TestDLS2Articulation(t *testing.T) {
	d := simple(nil)
	d.version = [2]uint16{2, 2}
	d.ins[0].v2 = true
	d.ins[0].conns = tc(c(srcNone, dstEG2Sus, sc(500)), c(srcVibrato, dstPitch, sc(30)))
	r := newRegion(0)
	r.v2 = true
	r.conns = tc(c(srcNone, dstEG1Attack, sc(1200)))
	d.ins[0].regions = []tRegion{r}
	wt, info := mustLoad(t, d)
	if info.VersionMajor != 2 || info.VersionMinor != 2 {
		t.Errorf("version %d.%d", info.VersionMajor, info.VersionMinor)
	}
	g := wt.Presets[0].Regions[0]
	near(t, "attack", g.VolumeEnvelope.Attack, 2)
	near(t, "EG2 sustain", g.ModulationEnvelope.Sustain, 0.5)
	near(t, "vibrato", g.VibLFOToPitch, 30)
}

func TestKeyGroupAndRanges(t *testing.T) {
	d := simple(nil)
	r := newRegion(0)
	r.keyLo, r.keyHi, r.velLo, r.velHi, r.group = 42, 46, 0, 0, 1
	ok := newRegion(0)
	ok.keyLo, ok.keyHi, ok.velLo, ok.velHi = 0, 500, 10, 90
	bad := newRegion(0)
	bad.keyLo, bad.keyHi = 50, 40
	d.ins[0].regions = []tRegion{r, ok, bad}
	wt, info := mustLoad(t, d)
	rs := wt.Presets[0].Regions
	if len(rs) != 2 || info.SkippedEmpty != 1 {
		t.Fatalf("regions %d, skipped %+v", len(rs), info)
	}
	if rs[0].ExclusiveClass != 1 || rs[0].VelLo != 0 || rs[0].VelHi != 127 {
		t.Errorf("group region %+v", rs[0])
	}
	if rs[1].KeyHi != 127 || rs[1].VelLo != 10 || rs[1].VelHi != 90 {
		t.Errorf("ranges %+v", rs[1])
	}
}

func TestStereoPairPan(t *testing.T) {
	d := simple(nil)
	l, r := newRegion(0), newRegion(0)
	l.channel, r.channel = 1, 2
	r.conns = tc(c(srcNone, dstPan, sc(-250)))
	mono := newRegion(0)
	mono.keyLo, mono.keyHi = 10, 20
	mono.channel = 1
	d.ins[0].regions = []tRegion{l, r, mono}
	wt, _ := mustLoad(t, d)
	rs := wt.Presets[0].Regions
	near(t, "left", rs[0].Pan, -1)
	near(t, "right", rs[1].Pan, 0.5)
	near(t, "mono", rs[2].Pan, 0)
}

func TestLoops(t *testing.T) {
	data := make([]byte, 200)
	mk := func(wave, reg *tWsmp) synth.Region {
		d := simple(nil)
		d.waves[0].data = data
		d.waves[0].wsmp = wave
		d.ins[0].regions[0].wsmp = reg
		return first(t, d)
	}
	cases := []struct {
		name       string
		wave, reg  *tWsmp
		loop       synth.RegionLoop
		start, end int
		root       uint8
	}{
		{"forward", nil, &tWsmp{unity: 61, loops: []tLoop{{loopForward, 10, 20}}}, synth.RegionLoopContinuous, 10, 30, 61},
		{"release", nil, &tWsmp{unity: 60, loops: []tLoop{{loopRelease, 5, 50}}}, synth.RegionLoopSustain, 5, 55, 60},
		{"from the wave", &tWsmp{unity: 48, loops: []tLoop{{loopForward, 1, 2}}}, nil, synth.RegionLoopContinuous, 1, 3, 48},
		{"region wins", &tWsmp{unity: 48, loops: []tLoop{{loopForward, 1, 2}}}, &tWsmp{unity: 50}, synth.RegionLoopNone, 0, 0, 50},
		{"clamped", nil, &tWsmp{unity: 60, loops: []tLoop{{loopForward, 90, 500}}}, synth.RegionLoopContinuous, 90, 100, 60},
		{"past the end", nil, &tWsmp{unity: 60, loops: []tLoop{{loopForward, 400, 5}}}, synth.RegionLoopNone, 0, 0, 60},
		{"empty", nil, &tWsmp{unity: 60, loops: []tLoop{{loopForward, 5, 0}}}, synth.RegionLoopNone, 0, 0, 60},
		{"unknown type", nil, &tWsmp{unity: 60, loops: []tLoop{{7, 5, 10}}}, synth.RegionLoopNone, 0, 0, 60},
		{"no wsmp", nil, nil, synth.RegionLoopNone, 0, 0, 60},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := mk(c.wave, c.reg)
			if r.Loop != c.loop || r.LoopStart != c.start || r.LoopEnd != c.end || r.RootKey != c.root {
				t.Errorf("loop %d %d-%d root %d, want %d %d-%d root %d",
					r.Loop, r.LoopStart, r.LoopEnd, r.RootKey, c.loop, c.start, c.end, c.root)
			}
			if r.Start != 0 || r.End != 100 {
				t.Errorf("range %d-%d", r.Start, r.End)
			}
		})
	}
}

func TestPoolTableIndirection(t *testing.T) {
	d := tDLS{
		waves: []tWave{
			{name: "a", data: pcm16(1000, 1000)},
			{name: "b", data: pcm16(2000, 2000, 2000)},
		},
		cues: []int{1, 0}, // cue 0 is wave b.
		ins: []tIns{{regions: []tRegion{
			func() tRegion { r := newRegion(0); r.keyHi = 60; return r }(),
			func() tRegion { r := newRegion(1); r.keyLo = 61; return r }(),
		}}},
	}
	wt, _ := mustLoad(t, d)
	if wt.Samples[0].Name != "b" || wt.Samples[1].Name != "a" {
		t.Errorf("samples %q %q", wt.Samples[0].Name, wt.Samples[1].Name)
	}
	rs := wt.Presets[0].Regions
	if rs[0].Sample != 0 || rs[1].Sample != 1 || len(wt.Samples[rs[0].Sample].Data) != 3 {
		t.Errorf("regions %+v", rs)
	}
	if rs[0].RootKey != 60 || rs[0].Loop != synth.RegionLoopNone {
		t.Errorf("defaults without wsmp: %+v", rs[0])
	}
}

func TestMissingPoolTable(t *testing.T) {
	d := simple(nil)
	d.noPtbl = true
	d.waves = append(d.waves, tWave{name: "two", data: pcm16(1, 2)})
	wt, info := mustLoad(t, d)
	if len(wt.Samples) != 2 || wt.Samples[1].Name != "two" || info.Regions != 1 {
		t.Errorf("samples %d %+v", len(wt.Samples), info)
	}
}

func TestSampleFormats(t *testing.T) {
	d := simple(nil)
	d.waves = []tWave{
		{name: "u8", bits: 8, data: []byte{0, 128, 255, 64}},
		{name: "stereo16", channels: 2, data: pcm16(100, -100, 200, -200, 300, -300)},
		{name: "stereo8", channels: 2, bits: 8, data: []byte{255, 0, 128, 0}},
		{name: "rate", rate: 44100, data: pcm16(1)},
		{name: "norate", rate: 0, data: pcm16(1)},
	}
	d.waves[3].rate = 11025
	wt, _ := mustLoad(t, d)
	want := [][]float32{
		{-1, 0, 127.0 / 128, -0.5},
		{100.0 / 32768, 200.0 / 32768, 300.0 / 32768},
		{127.0 / 128, 0},
	}
	for i, w := range want {
		got := wt.Samples[i].Data
		if len(got) != len(w) {
			t.Fatalf("%s: %v", wt.Samples[i].Name, got)
		}
		for j := range w {
			if got[j] != w[j] {
				t.Errorf("%s[%d] = %v, want %v", wt.Samples[i].Name, j, got[j], w[j])
			}
		}
	}
	if wt.Samples[3].RateHz != 11025 || wt.Samples[4].RateHz != 22050 {
		t.Errorf("rates %d %d", wt.Samples[3].RateHz, wt.Samples[4].RateHz)
	}
}

func TestSkippedRegions(t *testing.T) {
	d := simple(nil)
	d.waves = append(d.waves,
		tWave{name: "adpcm", tag: 2, data: []byte{1, 2, 3, 4}},
		tWave{name: "24", bits: 24, data: []byte{1, 2, 3}},
		tWave{name: "empty"},
	)
	mk := func(wave uint32) tRegion {
		r := newRegion(wave)
		r.keyLo, r.keyHi = uint8ToU16(wave), uint8ToU16(wave)
		return r
	}
	nolink := newRegion(0)
	nolink.noLink = true
	d.ins[0].regions = []tRegion{mk(0), mk(1), mk(2), mk(3), mk(9), nolink}
	wt, info := mustLoad(t, d)
	if len(wt.Presets[0].Regions) != 1 || info.Regions != 1 {
		t.Fatalf("regions %+v", info)
	}
	if info.SkippedUnsupported != 2 || info.SkippedEmpty != 1 || info.SkippedMissing != 2 {
		t.Errorf("skips %+v", info)
	}
}

func uint8ToU16(v uint32) uint16 { return uint16(v) }

func TestEmptyPlaceholderRMI(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/midi/info-dls.rmi")
	if err != nil {
		t.Fatal(err)
	}
	rmi, err := midi.ReadRMI(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if rmi.DLS == nil {
		t.Fatal("no embedded DLS")
	}
	wt, info, err := LoadWithOptions(bytes.NewReader(rmi.DLS), LoadOptions{})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(wt.Presets) != 0 || len(wt.Samples) != 0 || info.Instruments != 0 || info.Regions != 0 {
		t.Errorf("placeholder: %+v %+v", wt, info)
	}
	if info.VersionMajor != 1 || info.VersionMinor != 0 {
		t.Errorf("version %d.%d", info.VersionMajor, info.VersionMinor)
	}
}

func TestLeniency(t *testing.T) {
	good := simple(tc(c(srcNone, dstPitch, sc(10)))).bytes()
	check := func(t *testing.T, data []byte) {
		t.Helper()
		wt, info, err := LoadWithOptions(bytes.NewReader(data), LoadOptions{})
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if info.Regions != 1 || len(wt.Presets) != 1 {
			t.Errorf("info %+v", info)
		}
	}
	t.Run("wrong RIFF size", func(t *testing.T) {
		d := append([]byte(nil), good...)
		d[4], d[5], d[6], d[7] = 1, 0, 0, 0
		check(t, d)
	})
	t.Run("trailing stray bytes", func(t *testing.T) {
		check(t, append(append([]byte(nil), good...), 1, 2, 3))
	})
	t.Run("unknown top level chunks", func(t *testing.T) {
		d := append([]byte(nil), good[:12]...)
		d = append(d, wchunk("dlid", make([]byte, 16))...)
		d = append(d, wchunk("xxxx", []byte{1, 2, 3})...)
		d = append(d, good[12:]...)
		check(t, d)
	})
	t.Run("chunks in any order", func(t *testing.T) {
		// Move colh behind the lists.
		colh := wchunk("colh", le(uint32(1)))
		d := bytes.Replace(good, colh, nil, 1)
		d = append(d, colh...)
		check(t, d)
	})
	t.Run("unknown lists", func(t *testing.T) {
		d := simple(nil)
		d.ins[0].regions[0].conns = nil
		// An unknown list and chunk inside an instrument are skipped.
		raw := d.bytes()
		extra := list("zzzz", wchunk("abcd", []byte{1}))
		raw = append(raw[:12], append(extra, raw[12:]...)...)
		check(t, raw)
	})
	t.Run("colh count differs", func(t *testing.T) {
		d := bytes.Replace(good, wchunk("colh", le(uint32(1))), wchunk("colh", le(uint32(7))), 1)
		check(t, d)
	})
}

func TestBadStructure(t *testing.T) {
	good := simple(nil).bytes()
	cases := map[string][]byte{
		"empty":         nil,
		"short header":  good[:8],
		"not RIFF":      append([]byte("RIFX"), good[4:]...),
		"not DLS":       append(append([]byte(nil), good[:8]...), append([]byte("sfbk"), good[12:]...)...),
		"truncated":     good[:len(good)-10],
		"truncated end": good[:len(good)-3],
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(bytes.NewReader(data))
			if !errors.Is(err, ErrFormat) {
				t.Errorf("err = %v, want ErrFormat", err)
			}
		})
	}

	nocolh := simple(nil)
	nocolh.noColh = true
	if _, err := Load(bytes.NewReader(nocolh.bytes())); !errors.Is(err, ErrFormat) {
		t.Errorf("no colh: %v", err)
	}
}

func TestBadRecords(t *testing.T) {
	t.Run("ptbl too many cues", func(t *testing.T) {
		d := simple(nil)
		raw := d.bytes()
		i := bytes.Index(raw, []byte("ptbl"))
		// cCues is at i+12: claim a huge count in the same size chunk.
		raw[i+12], raw[i+13], raw[i+14], raw[i+15] = 0xff, 0xff, 0xff, 0x7f
		if _, err := Load(bytes.NewReader(raw)); !errors.Is(err, ErrFormat) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("ptbl too short", func(t *testing.T) {
		if _, err := poolCues([]byte{8, 0, 0}, true, nil); !errors.Is(err, ErrFormat) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("art cc count", func(t *testing.T) {
		raw := simple(tc(c(srcNone, dstPitch, sc(1)))).bytes()
		i := bytes.Index(raw, []byte("art1"))
		raw[i+12], raw[i+13], raw[i+14], raw[i+15] = 9, 0, 0, 0
		if _, err := Load(bytes.NewReader(raw)); !errors.Is(err, ErrFormat) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("short rgnh", func(t *testing.T) {
		raw := simple(nil).bytes()
		i := bytes.Index(raw, []byte("rgnh"))
		raw[i+4] = 4 // size 4; the remaining 8 bytes parse as stray bytes of the list.
		if _, err := Load(bytes.NewReader(raw)); !errors.Is(err, ErrFormat) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("chunk exceeds its list", func(t *testing.T) {
		raw := simple(nil).bytes()
		i := bytes.Index(raw, []byte("wlnk"))
		raw[i+4], raw[i+5] = 0xff, 0x7f
		if _, err := Load(bytes.NewReader(raw)); !errors.Is(err, ErrFormat) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("short vers", func(t *testing.T) {
		raw := simple(nil).bytes()
		i := bytes.Index(raw, []byte("vers"))
		raw[i+4] = 2
		if _, err := Load(bytes.NewReader(raw)); !errors.Is(err, ErrFormat) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("instrument without insh", func(t *testing.T) {
		raw := simple(nil).bytes()
		i := bytes.Index(raw, []byte("insh"))
		copy(raw[i:], "xxxx")
		if _, err := Load(bytes.NewReader(raw)); !errors.Is(err, ErrFormat) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestDuplicateChunks(t *testing.T) {
	raw := simple(nil).bytes()
	i := bytes.Index(raw, []byte("ptbl"))
	size := int(le32(raw[i+4:]))
	dup := append(append([]byte(nil), raw...), raw[i:i+8+size]...)
	if _, err := Load(bytes.NewReader(dup)); !errors.Is(err, ErrFormat) {
		t.Errorf("err = %v", err)
	}
}

func TestRegionLimit(t *testing.T) {
	d := simple(nil)
	var rs []tRegion
	for range 10 {
		rs = append(rs, newRegion(0))
	}
	d.ins[0].regions = rs
	_, _, err := LoadWithOptions(bytes.NewReader(d.bytes()), LoadOptions{MaxRegions: 9})
	if !errors.Is(err, ErrFormat) {
		t.Errorf("err = %v", err)
	}
	if _, _, err := LoadWithOptions(bytes.NewReader(d.bytes()), LoadOptions{MaxRegions: 10}); err != nil {
		t.Errorf("at the limit: %v", err)
	}
}

func TestOverlappingCuesAreBounded(t *testing.T) {
	// Every cue points into a big wave pool at its own offset, each wave
	// claiming the rest of the pool: the bytes read would be quadratic.
	pool := bytes.Repeat([]byte{0}, 4000)
	copy(pool, "LIST")
	copy(pool[8:], "wave")
	var wave []byte
	wave = append(wave, "LIST"...)
	wave = append(wave, le(uint32(len(pool)-8))...)
	wave = append(wave, "wave"...)
	pool = append(wave, pool[12:]...)
	// Each 8-aligned offset past the first is another LIST/wave header.
	for off := 12; off+12 < len(pool); off += 12 {
		copy(pool[off:], "LIST")
		copy(pool[off+4:], le(uint32(len(pool)-off-8)))
		copy(pool[off+8:], "wave")
	}
	var cues []uint32
	for off := 0; off+12 < len(pool); off += 12 {
		cues = append(cues, uint32(off))
	}
	if _, err := loadWaves(cues, pool); !errors.Is(err, ErrFormat) {
		t.Errorf("err = %v, want ErrFormat", err)
	}
}

func TestSharedCuesShareData(t *testing.T) {
	d := simple(nil)
	d.cues = []int{0, 0, 0}
	wt, info := mustLoad(t, d)
	if len(wt.Samples) != 3 || info.Waves != 3 {
		t.Fatalf("samples %d", len(wt.Samples))
	}
	if &wt.Samples[0].Data[0] != &wt.Samples[2].Data[0] {
		t.Error("identical cues do not share their data")
	}
}

func TestShortReadsAreFormatErrors(t *testing.T) {
	raw := simple(nil).bytes()
	for n := range len(raw) {
		wt, _, err := LoadWithOptions(bytes.NewReader(raw[:n]), LoadOptions{})
		if err != nil && !errors.Is(err, ErrFormat) {
			t.Fatalf("cut at %d: %v", n, err)
		}
		if err == nil && wt == nil {
			t.Fatalf("cut at %d: nil bank without error", n)
		}
	}
}

func FuzzLoad(f *testing.F) {
	f.Add(simple(nil).bytes())
	r := newRegion(0)
	r.v2 = true
	r.wsmp = &tWsmp{unity: 60, loops: []tLoop{{loopRelease, 1, 3}}}
	r.conns = tc(
		c(srcNone, dstEG1Attack, sc(100)), c(srcLFO, dstPitch, sc(50)),
		c(srcKey, dstEG1Decay, sc(128)), c(srcNone, dstCutoff, sc(6900)),
		tConn{src: srcEG2, dst: dstPitch, trans: transInvert | transBipolar, scale: sc(100)},
	)
	d := simple(nil)
	d.ins[0].regions = []tRegion{r}
	d.ins[0].conns = tc(c(srcNone, dstPan, sc(100)))
	d.waves = append(d.waves, tWave{bits: 8, channels: 2, data: []byte{1, 2, 3, 4}})
	f.Add(d.bytes())
	f.Add(simple(nil).bytes()[:200])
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
			if p.Bank > 127*128+127 || p.Program > 127 {
				t.Fatalf("preset %d:%d", p.Bank, p.Program)
			}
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
				if r.KeyLo > r.KeyHi || r.KeyHi > 127 || r.VelLo > r.VelHi || r.VelHi > 127 || r.RootKey > 127 {
					t.Fatalf("ranges %+v", r)
				}
				if r.Attenuation < 0 || r.Pan < -1 || r.Pan > 1 || math.IsNaN(r.Tune) || math.IsNaN(r.ScaleTuning) {
					t.Fatalf("out of range region %+v", r)
				}
				for _, v := range []float64{
					r.VolumeEnvelope.Delay, r.VolumeEnvelope.Attack, r.VolumeEnvelope.Hold,
					r.VolumeEnvelope.Decay, r.VolumeEnvelope.Release, r.VolumeEnvelope.Sustain,
					r.ModulationEnvelope.Decay, r.ModulationEnvelope.Sustain,
					r.ModulationLFO.Frequency, r.VibratoLFO.Frequency, r.FilterCutoff, r.FilterQ,
				} {
					if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
						t.Fatalf("bad value %v in %+v", v, r)
					}
				}
			}
		}
		if n != info.Regions {
			t.Fatalf("Regions = %d, counted %d", info.Regions, n)
		}
	})
}

// explicit returns the modulators of r without the implied DLS defaults
// that every region carries when it does not set them itself.
func explicit(r synth.Region) []synth.Modulator {
	if len(r.Modulators) == 0 {
		return nil
	}
	var out []synth.Modulator
	for _, m := range r.Modulators {
		implied := false
		for _, d := range impliedMods(nil) {
			implied = implied || reflect.DeepEqual(m, d)
		}
		if !implied {
			out = append(out, m)
		}
	}
	return out
}
