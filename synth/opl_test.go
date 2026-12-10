package synth_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/opl"
)

func oplFormat() audio.Format {
	return audio.Format{RateHz: 49716, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
}

func oplNote(t *testing.T, v synth.Voice[float32], frame int64) {
	t.Helper()
	regs := []synth.OPLWrite{
		{Address: 0x20, Value: 0x01}, {Address: 0x23, Value: 0x01},
		{Address: 0x40, Value: 0x10}, {Address: 0x43, Value: 0x00},
		{Address: 0x60, Value: 0xF0}, {Address: 0x63, Value: 0xF0},
		{Address: 0x80, Value: 0x77}, {Address: 0x83, Value: 0x77},
		{Address: 0xA0, Value: 0x98}, {Address: 0xB0, Value: 0x31},
	}
	for _, r := range regs {
		if err := v.Schedule(synth.VoiceEvent{Frame: frame, Control: r}); err != nil {
			t.Fatal(err)
		}
	}
}

func peak(buf audio.Buffer[float32]) float64 {
	var p float64
	for _, plane := range buf {
		for _, s := range plane {
			p = math.Max(p, math.Abs(float64(s)))
		}
	}
	return p
}

// A register-programmed note must sound after Trigger, be silent before it,
// follow the gain, and go silent after Cut. If the scheduler or chip wiring
// breaks, OPL music plays nothing or ignores note on/off.
func TestOPLVoicePlaysScheduledNote(t *testing.T) {
	v, err := synth.OPL[float32]{Variant: opl.YM3812}.NewVoice(oplFormat())
	if err != nil {
		t.Fatal(err)
	}
	if v.Active() {
		t.Fatal("new voice is active")
	}
	oplNote(t, v, 0)
	if err := v.Schedule(synth.VoiceEvent{Frame: 2000, Control: synth.Trigger{Gain: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := v.Schedule(synth.VoiceEvent{Frame: 4000, Control: synth.Cut{}}); err != nil {
		t.Fatal(err)
	}
	read := func(n int) audio.Buffer[float32] {
		buf := audio.Buffer[float32]{make([]float32, n), make([]float32, n)}
		if got, err := v.ReadFrames(buf); err != nil || got != n {
			t.Fatalf("ReadFrames = %d, %v", got, err)
		}
		return buf
	}
	if p := peak(read(2000)); p != 0 {
		t.Errorf("before Trigger peak = %v, want silence", p)
	}
	sounding := read(2000)
	if peak(sounding) < 0.01 || !v.Active() {
		t.Errorf("after Trigger peak = %v active = %v", peak(sounding), v.Active())
	}
	for i := range sounding[0] {
		if sounding[0][i] != sounding[1][i] {
			t.Fatal("mono chip output must be duplicated on both channels")
		}
	}
	if p := peak(read(500)); p != 0 || v.Active() {
		t.Errorf("after Cut peak = %v active = %v", p, v.Active())
	}
}

// Half gain must halve the amplitude of the same patch.
func TestOPLGainScalesOutput(t *testing.T) {
	render := func(gain float64) float64 {
		v, err := synth.OPL[float32]{Variant: opl.YM3812}.NewVoice(oplFormat())
		if err != nil {
			t.Fatal(err)
		}
		oplNote(t, v, 0)
		if err := v.Schedule(synth.VoiceEvent{Control: synth.Trigger{Gain: gain}}); err != nil {
			t.Fatal(err)
		}
		buf := audio.Buffer[float32]{make([]float32, 3000), make([]float32, 3000)}
		if _, err := v.ReadFrames(buf); err != nil {
			t.Fatal(err)
		}
		return peak(buf)
	}
	full, half := render(1), render(0.5)
	if full == 0 || math.Abs(half/full-0.5) > 0.01 {
		t.Fatalf("peaks full %v half %v, want ratio 0.5", full, half)
	}
}

// Invalid controls are rejected up front so a bad song cannot corrupt a
// playing voice.
func TestOPLScheduleRejectsInvalidControls(t *testing.T) {
	v, err := synth.OPL[float32]{Variant: opl.YM3812}.NewVoice(oplFormat())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		event synth.VoiceEvent
	}{
		{"gain above one", synth.VoiceEvent{Control: synth.Trigger{Gain: 1.5}}},
		{"NaN gain", synth.VoiceEvent{Control: synth.SetGain{Gain: math.NaN()}}},
		{"pitched trigger", synth.VoiceEvent{Control: synth.Trigger{Gain: 1, Pitch: synth.Pitch{Kind: synth.PitchHz, Value: 440}}}},
		{"unsupported control", synth.VoiceEvent{Control: synth.Release{}}},
		{"negative frame", synth.VoiceEvent{Frame: -1, Control: synth.Cut{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := v.Schedule(tt.event); err == nil {
				t.Fatal("Schedule accepted the event")
			}
		})
	}
	wrong := audio.Buffer[float32]{make([]float32, 4)}
	if _, err := v.ReadFrames(wrong); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("mono buffer for stereo voice: err = %v, want ErrFormat", err)
	}
	bad := oplFormat()
	bad.Layout = nil
	if _, err := (synth.OPL[float32]{Variant: opl.YM3812}).NewVoice(bad); err == nil {
		t.Error("NewVoice accepted an empty layout")
	}
	for _, chip := range []opl.Variant{0, opl.YMF262 + 1} {
		if _, err := (synth.OPL[float32]{Variant: chip}).NewVoice(oplFormat()); err == nil {
			t.Errorf("NewVoice accepted chip %v", chip)
		}
	}
}

// NTS (register 08h bit 6) picks the F-number bit that adds to the key scale
// rate number: NTS 0 takes bit 9 and NTS 1 takes bit 8 (W: Nuked OPL3 and
// MAME fmopl renders of the same register writes decay fast with bit 9 set
// under NTS 0 and bit 8 set under NTS 1; the YM3812 manual 3-1-3 text
// states the opposite). With KSR on, the note whose selected bit is set
// raises the rate by one step and decays faster, which measured about 4.6 dB
// per second.
func TestOPLNoteSelectKeyScaleRate(t *testing.T) {
	level := func(nts, high uint8) float64 {
		v, err := synth.OPL[float32]{Variant: opl.YM3812}.NewVoice(oplFormat())
		if err != nil {
			t.Fatal(err)
		}
		regs := []synth.OPLWrite{
			{Address: 0x08, Value: nts << 6},
			{Address: 0x20, Value: 0x01}, {Address: 0x23, Value: 0x11},
			{Address: 0x40, Value: 0x3F}, {Address: 0x43, Value: 0x00},
			{Address: 0x60, Value: 0xFF}, {Address: 0x63, Value: 0xF2},
			{Address: 0x80, Value: 0xFF}, {Address: 0x83, Value: 0xF0},
			{Address: 0xC0, Value: 0x01}, {Address: 0xA0, Value: 0x80},
			{Address: 0xB0, Value: 0x20 | 5<<2 | high},
		}
		for _, r := range regs {
			if err := v.Schedule(synth.VoiceEvent{Control: r}); err != nil {
				t.Fatal(err)
			}
		}
		if err := v.Schedule(synth.VoiceEvent{Control: synth.Trigger{Gain: 1}}); err != nil {
			t.Fatal(err)
		}
		const rate = 49716
		buf := audio.Buffer[float32]{make([]float32, rate), make([]float32, rate)}
		if _, err := v.ReadFrames(buf); err != nil {
			t.Fatal(err)
		}
		var sum float64
		tail := buf[0][rate*9/10:]
		for _, s := range tail {
			sum += float64(s) * float64(s)
		}
		return 10 * math.Log10(sum/float64(len(tail)))
	}
	for _, tc := range []struct {
		nts          uint8
		fast, slow   uint8
		selectedName string
	}{
		{nts: 0, fast: 2, slow: 1, selectedName: "bit 9"},
		{nts: 1, fast: 1, slow: 2, selectedName: "bit 8"},
	} {
		diff := level(tc.nts, tc.slow) - level(tc.nts, tc.fast)
		if diff < 3 || diff > 6 {
			t.Errorf("NTS %d: level after 1 s with %s set is %.1f dB below the other note, want 3 to 6 dB",
				tc.nts, tc.selectedName, diff)
		}
	}
}

// A voice carries the chip's two sides. On the YMF262 with NEW set, $C0
// bit 5 (B) alone sends a channel to the right side only (S: YMF262
// datasheet 1994.11, page 14, CHA to CHD; W: B is right on Nuked OPL3,
// ymfm and MAME ymf262), so the voice's right plane sounds and its left
// plane stays silent, whichever plane order the layout uses.
func TestOPLVoiceRightSide(t *testing.T) {
	for _, layout := range []audio.Layout{
		{audio.FrontLeft, audio.FrontRight},
		{audio.FrontRight, audio.FrontLeft},
	} {
		format := oplFormat()
		format.Layout = layout
		v, err := synth.OPL[float32]{Variant: opl.YMF262}.NewVoice(format)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []synth.OPLWrite{
			{Address: 0x105, Value: 0x01},
			{Address: 0x20, Value: 0x21}, {Address: 0x23, Value: 0x21},
			{Address: 0x40, Value: 0x3f}, {Address: 0x43, Value: 0x00},
			{Address: 0x60, Value: 0xf0}, {Address: 0x63, Value: 0xf0},
			{Address: 0x80, Value: 0x0f}, {Address: 0x83, Value: 0x0f},
			{Address: 0xc0, Value: 0x20},
			{Address: 0xa0, Value: 0x41}, {Address: 0xb0, Value: 0x32},
		} {
			if err := v.Schedule(synth.VoiceEvent{Control: r}); err != nil {
				t.Fatal(err)
			}
		}
		if err := v.Schedule(synth.VoiceEvent{Control: synth.Trigger{Gain: 1}}); err != nil {
			t.Fatal(err)
		}
		buf := audio.Buffer[float32]{make([]float32, 4000), make([]float32, 4000)}
		if _, err := v.ReadFrames(buf); err != nil {
			t.Fatal(err)
		}
		right, left := 1, 0
		if layout[0] == audio.FrontRight {
			right, left = 0, 1
		}
		var power [2]float64
		for p := range buf {
			for _, s := range buf[p] {
				power[p] += float64(s) * float64(s)
			}
		}
		if power[left] != 0 || power[right] < 1 {
			t.Errorf("layout %v: left power %v, right power %v, want right only", layout, power[left], power[right])
		}
	}
}

// renderOPLWave renders a sine patch whose carrier selects waveform 1 (half
// sine) through register $E3, with register $01 set to enable, and returns
// the left channel.
func renderOPLWave(t *testing.T, v synth.Voice[float32], enable uint8) []float32 {
	t.Helper()
	oplNote(t, v, 0)
	for _, w := range []synth.OPLWrite{{Address: 0x01, Value: enable}, {Address: 0xE3, Value: 0x01}} {
		if err := v.Schedule(synth.VoiceEvent{Control: w}); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.Schedule(synth.VoiceEvent{Control: synth.Trigger{Gain: 1}}); err != nil {
		t.Fatal(err)
	}
	buf := audio.Buffer[float32]{make([]float32, 2000), make([]float32, 2000)}
	if _, err := v.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	return buf[0]
}

// The YM3812 datasheet (catalog LSI-2138123, "Wave Select") enables the
// waveforms of registers $E0 to $F5 only while bit 5 of register $01 is set,
// and is "fully compatible with YM3526 (OPL)" while it is clear. The YM3526
// datasheet has no wave select at all. So an OPL plays the sine wave
// whatever those registers hold, an OPL2 does too with bit 5 clear, and an
// OPL2 with bit 5 set plays the half sine of waveform 1, whose negative half
// is silent.
func TestOPLIgnoresWaveSelect(t *testing.T) {
	newVoice := func(v synth.Voice[float32], err error) synth.Voice[float32] {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	ym3526 := renderOPLWave(t, newVoice(synth.OPL[float32]{Variant: opl.YM3526}.NewVoice(oplFormat())), 0x20)
	opl2Off := renderOPLWave(t, newVoice(synth.OPL[float32]{Variant: opl.YM3812}.NewVoice(oplFormat())), 0x00)
	opl2On := renderOPLWave(t, newVoice(synth.OPL[float32]{Variant: opl.YM3812}.NewVoice(oplFormat())), 0x20)

	if !slices.Equal(ym3526, opl2Off) {
		t.Error("OPL with wave select written differs from OPL2 with wave select disabled")
	}
	// Peaks after the attack. The output DC filter moves a half sine down
	// only slowly, so its negative swing stays well short of its positive one.
	swing := func(s []float32) (lo, hi float64) {
		for _, x := range s[500:] {
			lo, hi = math.Min(lo, float64(x)), math.Max(hi, float64(x))
		}
		return lo, hi
	}
	lo, hi := swing(ym3526)
	if hi < 0.01 || math.Abs(lo+hi) > 0.1*hi {
		t.Errorf("OPL swing %v to %v, want a symmetric sine", lo, hi)
	}
	lo, hi = swing(opl2On)
	if hi < 0.01 || -lo > 0.5*hi {
		t.Errorf("OPL2 with wave select swing %v to %v, want a half sine", lo, hi)
	}
}

// The YM3812 datasheet gives timer 1 a range of 80 us to 20.4 ms and timer
// 2 one of 320 us to 82 ms: 256 steps of 80 and 320 us. Register $04 holds
// RST, MASK T1, MASK T2, ST2 and ST1; the status register holds IRQ, FLAG
// T1 and FLAG T2 in bits 7, 6 and 5.
func TestOPLTimersSetStatusFlags(t *testing.T) {
	const tick1, tick2 = 288, 1152 // 80.46 and 321.8 us at opl.ClockHz.
	if us := tick1 / opl.ClockHz * 1e6; math.Abs(us-80) > 1 {
		t.Fatalf("timer 1 tick %v us, want 80", us)
	}
	ts := opl.NewTimers()
	ts.Write(0x02, 0xFF, 0) // 1 tick
	ts.Write(0x03, 0xFE, 0) // 2 ticks
	ts.Write(0x04, 0x03, 0) // start both
	if s := ts.Status(tick1 - 1); s != 0 {
		t.Errorf("status before the first overflow = %#02x, want 0", s)
	}
	if at, ok := ts.NextIRQ(0); !ok || at != tick1 {
		t.Errorf("NextIRQ = %d, %v, want %d", at, ok, tick1)
	}
	if s := ts.Status(tick1); s != 0xC0 {
		t.Errorf("status after timer 1 = %#02x, want IRQ and FLAG T1 (0xC0)", s)
	}
	if s := ts.Status(2 * tick2); s != 0xE0 {
		t.Errorf("status after both = %#02x, want 0xE0", s)
	}
	ts.Write(0x04, 0x80, 2*tick2) // RST
	if s := ts.Status(2 * tick2); s != 0 {
		t.Errorf("status after RST = %#02x, want 0", s)
	}
	ts.Write(0x04, 0x43, 2*tick2) // timer 1 masked
	if s := ts.Status(4 * tick2); s != 0xA0 {
		t.Errorf("status with timer 1 masked = %#02x, want IRQ and FLAG T2 (0xA0)", s)
	}
}
