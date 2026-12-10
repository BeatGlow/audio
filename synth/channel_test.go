package synth

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth/midi"
)

// recEngine records the calls a Renderer makes to its engine.
type recEngine struct {
	calls  []string
	params [16]channelParams
	// holdsSustained is what the engine reports as its bank's
	// SostenutoHoldsSustained.
	holdsSustained bool
}

func (r *recEngine) sostenutoHoldsSustained(uint8) bool { return r.holdsSustained }

func (r *recEngine) noteOn(ch, key, vel uint8) {
	r.calls = append(r.calls, fmt.Sprintf("on %d %d %d", ch, key, vel))
}
func (r *recEngine) noteOff(ch, key uint8) {
	r.calls = append(r.calls, fmt.Sprintf("off %d %d", ch, key))
}
func (r *recEngine) keyUp(uint8, uint8) {} // only a notification; tests check the note offs.
func (r *recEngine) pedalOff(ch, key uint8) {
	r.calls = append(r.calls, fmt.Sprintf("pedal-off %d %d", ch, key))
}
func (r *recEngine) resetPolyPressure(ch uint8) {
	r.calls = append(r.calls, fmt.Sprintf("pressure-reset %d", ch))
}
func (r *recEngine) soundOff(ch uint8) { r.calls = append(r.calls, fmt.Sprintf("sound-off %d", ch)) }
func (r *recEngine) programChange(ch uint8, _ uint16, p uint8) {
	r.calls = append(r.calls, fmt.Sprintf("program %d %d", ch, p))
}
func (r *recEngine) polyPressure(ch, key, v uint8) {
	r.calls = append(r.calls, fmt.Sprintf("pressure %d %d %d", ch, key, v))
}

func (r *recEngine) setChannel(ch uint8, p channelParams) {
	r.params[ch] = p
	r.calls = append(r.calls, fmt.Sprintf("set %d", ch))
}
func (r *recEngine) render(left, right []float32) { clear(left); clear(right) }
func (r *recEngine) active() bool                 { return false }
func (r *recEngine) reset() {
	r.calls = append(r.calls, "reset")
	for i := range r.params {
		r.params[i] = defaultChannelParams
	}
}

type recBank struct{ e *recEngine }

func (b recBank) newEngine(int) engine { return b.e }

func newRecSynth(t *testing.T) (*Renderer[float32], *recEngine) {
	t.Helper()
	e := &recEngine{}
	format := audio.Format{RateHz: 48000, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	s, err := NewRenderer[float32](format, recBank{e})
	if err != nil {
		t.Fatal(err)
	}
	for i := range e.params {
		e.params[i] = defaultChannelParams
	}
	return s, e
}

func cc(ch, n, v uint8) midi.Message {
	return midi.Message{Status: midi.ControlChange | midi.Status(ch), Data1: n, Data2: v}
}
func noteOn(ch, key uint8) midi.Message {
	return midi.Message{Status: midi.NoteOn | midi.Status(ch), Data1: key, Data2: 100}
}
func noteOff(ch, key uint8) midi.Message {
	return midi.Message{Status: midi.NoteOff | midi.Status(ch), Data1: key}
}
func bend(ch uint8, wheel uint16) midi.Message {
	return midi.Message{Status: midi.PitchBend | midi.Status(ch), Data1: uint8(wheel & 0x7F), Data2: uint8(wheel >> 7)}
}

// run applies the messages and returns the engine calls except channel
// parameter updates, which the tests read from recEngine.params.
func run(s *Renderer[float32], e *recEngine, msgs ...midi.Message) []string {
	e.calls = nil
	for _, m := range msgs {
		s.apply(m)
	}
	return slices.DeleteFunc(slices.Clone(e.calls), func(c string) bool { return len(c) > 3 && c[:3] == "set" })
}

func TestChannelControllersReachEngine(t *testing.T) {
	cases := []struct {
		name string
		msg  midi.Message
		want func(p channelParams) bool
	}{
		{"volume", cc(3, 7, 50), func(p channelParams) bool { return p.volume == 50 }},
		{"expression", cc(3, 11, 60), func(p channelParams) bool { return p.expression == 60 }},
		{"pan", cc(3, 10, 0), func(p channelParams) bool { return p.pan == 0 }},
		{"modulation", cc(3, 1, 90), func(p channelParams) bool { return p.modulation == 90 }},
		{"bend up", bend(3, 16383), func(p channelParams) bool { return p.bend == 2 }},
		{"bend down", bend(3, 0), func(p channelParams) bool { return p.bend == -2 }},
		{"bend center", bend(3, 8192), func(p channelParams) bool { return p.bend == 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, e := newRecSynth(t)
			run(s, e, cc(3, 7, 1), bend(3, 100)) // Move off the defaults first.
			run(s, e, tc.msg)
			if !tc.want(e.params[3]) {
				t.Errorf("params = %+v", e.params[3])
			}
			for ch, p := range e.params {
				if ch != 3 && p != defaultChannelParams {
					t.Errorf("channel %d changed: %+v", ch, p)
				}
			}
		})
	}
}

func TestChannelParamsOnlySentOnChange(t *testing.T) {
	s, e := newRecSynth(t)
	run(s, e, cc(0, 7, 80), cc(0, 64, 127))
	run(s, e, cc(0, 7, 80), bend(0, 8192), cc(0, 64, 127))
	if n := countPrefix(e.calls, "set"); n != 0 {
		t.Errorf("setChannel called %d times with unchanged parameters", n)
	}
	run(s, e, cc(0, 7, 81))
	if n := countPrefix(e.calls, "set"); n != 1 {
		t.Errorf("setChannel called %d times, want 1", n)
	}
}

func countPrefix(calls []string, prefix string) int {
	n := 0
	for _, c := range calls {
		if len(c) >= len(prefix) && c[:len(prefix)] == prefix {
			n++
		}
	}
	return n
}

func TestChannelBendRange(t *testing.T) {
	rpn := func(msb, lsb uint8) []midi.Message { return []midi.Message{cc(0, 101, msb), cc(0, 100, lsb)} }
	cases := []struct {
		name  string
		msgs  []midi.Message
		wheel uint16
		want  float64
	}{
		{"default two semitones", nil, 16383, 2},
		{"default half up", nil, 8192 + 4095, 2 * 4095 / 8191.0},
		{"default half down", nil, 4096, -1},
		{"twelve semitones", append(rpn(0, 0), cc(0, 6, 12)), 16383, 12},
		{"twelve semitones down", append(rpn(0, 0), cc(0, 6, 12)), 0, -12},
		{"cents add to range", append(rpn(0, 0), cc(0, 6, 1), cc(0, 38, 50)), 16383, 1.5},
		{"cents alone keep semitones", append(rpn(0, 0), cc(0, 38, 50)), 16383, 2.5},
		{"zero range", append(rpn(0, 0), cc(0, 6, 0)), 16383, 0},
		{"null rpn ignores data entry", append(rpn(127, 127), cc(0, 6, 12), cc(0, 38, 50)), 16383, 2},
		{"data entry without selection is ignored", []midi.Message{cc(0, 6, 12)}, 16383, 2},
		{"other rpn ignored", append(rpn(0, 3), cc(0, 6, 12)), 16383, 2},
		{"half selected rpn ignored", []midi.Message{cc(0, 101, 0), cc(0, 6, 12)}, 16383, 2},
		{"rpn deselected by null", append(append(rpn(0, 0), cc(0, 6, 5)), append(rpn(127, 127), cc(0, 6, 12))...), 16383, 5},
		{"nrpn select deselects rpn", append(append(rpn(0, 0), cc(0, 99, 1), cc(0, 98, 1)), cc(0, 6, 12)), 16383, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, e := newRecSynth(t)
			run(s, e, tc.msgs...)
			run(s, e, bend(0, tc.wheel))
			if got := e.params[0].bend; math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("bend = %v semitones, want %v", got, tc.want)
			}
		})
	}
}

// [S] MIDI 1.0 RPN 00 01 Channel Fine Tuning (100/8192 cents per step,
// 40 00 = A440) and 00 02 Channel Coarse Tuning (semitones, 40 = A440, LSB
// ignored). The expected values are measured renders, where Apple,
// FluidSynth, SpessaSynth and TSF agree: fine 60 00 is +50 cents, 00 00 is
// -100, coarse 42 is +200 and coarse 41 with fine 50 00 is +125.
func TestChannelTuningRPN(t *testing.T) {
	rpn := func(msb, lsb uint8) []midi.Message { return []midi.Message{cc(0, 101, msb), cc(0, 100, lsb)} }
	cases := []struct {
		name  string
		msgs  []midi.Message
		cents float64
	}{
		{"default", nil, 0},
		{"fine 60 00", append(rpn(0, 1), cc(0, 6, 0x60), cc(0, 38, 0)), 50},
		{"fine 00 00", append(rpn(0, 1), cc(0, 6, 0), cc(0, 38, 0)), -100},
		{"coarse 42", append(rpn(0, 2), cc(0, 6, 0x42)), 200},
		{"coarse LSB ignored", append(rpn(0, 2), cc(0, 6, 0x42), cc(0, 38, 0x7F)), 200},
		{"coarse 41 fine 50 00", append(append(rpn(0, 2), cc(0, 6, 0x41)), append(rpn(0, 1), cc(0, 6, 0x50), cc(0, 38, 0))...), 125},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, e := newRecSynth(t)
			run(s, e, tc.msgs...)
			if got := e.params[0].tuning * 100; math.Abs(got-tc.cents) > 1e-9 {
				t.Errorf("tuning = %v cents, want %v", got, tc.cents)
			}
		})
	}
}

// [S] MIDI 1.0 control change: "When an MSB is received, the receiver
// should set its concept of the LSB to zero." RPN 0 set to 1/50 and then
// MSB 2 alone is 2 semitones (FluidSynth 199 cents and SpessaSynth 198 at
// full bend); the same holds for RPN 1.
func TestChannelDataEntryMSBClearsLSB(t *testing.T) {
	s, e := newRecSynth(t)
	run(s, e, cc(0, 101, 0), cc(0, 100, 0), cc(0, 6, 1), cc(0, 38, 50), cc(0, 6, 2))
	if got := e.params[0].bendRange; got != 2 {
		t.Errorf("bend range = %v semitones, want 2", got)
	}
	run(s, e, cc(0, 100, 1), cc(0, 6, 0x60), cc(0, 38, 0x40), cc(0, 6, 0x60))
	if got := e.params[0].tuning * 100; math.Abs(got-50) > 1e-9 {
		t.Errorf("fine tuning = %v cents, want 50", got)
	}
}

func TestChannelBendRangeChangeUpdatesEngine(t *testing.T) {
	s, e := newRecSynth(t)
	run(s, e, bend(0, 16383))
	run(s, e, cc(0, 101, 0), cc(0, 100, 0), cc(0, 6, 7))
	if e.params[0].bend != 7 {
		t.Errorf("bend = %v, want 7 after the range change", e.params[0].bend)
	}
}

func TestChannelSustain(t *testing.T) {
	cases := []struct {
		name string
		msgs []midi.Message
		want []string
	}{
		{"off without pedal", []midi.Message{noteOn(0, 60), noteOff(0, 60)}, []string{"on 0 60 100", "off 0 60"}},
		{"deferred until pedal lifts",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), noteOff(0, 60), cc(0, 64, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"deferred off is not sent early",
			[]midi.Message{cc(0, 64, 64), noteOn(0, 60), noteOff(0, 60)},
			[]string{"on 0 60 100"}},
		{"value 63 is off",
			[]midi.Message{cc(0, 64, 63), noteOn(0, 60), noteOff(0, 60)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"key held at release stays",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), cc(0, 64, 0)},
			[]string{"on 0 60 100"}},
		{"pedal pressed after note off does not hold it",
			[]midi.Message{noteOn(0, 60), noteOff(0, 60), cc(0, 64, 127), cc(0, 64, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		// [W] A key struck again under sustain keeps the old note under the
		// pedal in FluidSynth, SpessaSynth, TSF and Apple renders (weight
		// 5). The pedal releases only the old note while the new key is
		// down.
		{"retrigger keeps the sustained note until the pedal lifts",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), noteOff(0, 60), noteOn(0, 60), cc(0, 64, 0)},
			[]string{"on 0 60 100", "on 0 60 100", "pedal-off 0 60"}},
		{"retrigger then release",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), noteOff(0, 60), noteOn(0, 60), noteOff(0, 60), cc(0, 64, 0)},
			[]string{"on 0 60 100", "on 0 60 100", "off 0 60"}},
		{"retriggered key released after the pedal",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), noteOff(0, 60), noteOn(0, 60), cc(0, 64, 0), noteOff(0, 60)},
			[]string{"on 0 60 100", "on 0 60 100", "pedal-off 0 60", "off 0 60"}},
		{"pedal is per channel",
			[]midi.Message{cc(1, 64, 127), noteOn(0, 60), noteOff(0, 60)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"velocity zero is deferred too",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), {Status: midi.NoteOn, Data1: 60}, cc(0, 64, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"keys release in order",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 64), noteOn(0, 60), noteOff(0, 64), noteOff(0, 60), cc(0, 64, 0)},
			[]string{"on 0 64 100", "on 0 60 100", "off 0 60", "off 0 64"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, e := newRecSynth(t)
			if got := run(s, e, tc.msgs...); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("calls = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChannelSostenuto(t *testing.T) {
	cases := []struct {
		name string
		msgs []midi.Message
		want []string
	}{
		{"latches keys down at press",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), noteOff(0, 60), cc(0, 66, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"latched off is deferred",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), noteOff(0, 60)},
			[]string{"on 0 60 100"}},
		{"keys pressed later are not latched",
			[]midi.Message{cc(0, 66, 127), noteOn(0, 60), noteOff(0, 60)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"only latched key is held",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), noteOn(0, 64), noteOff(0, 64), noteOff(0, 60)},
			[]string{"on 0 60 100", "on 0 64 100", "off 0 64"}},
		{"release while key is still down sends nothing",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), cc(0, 66, 0)},
			[]string{"on 0 60 100"}},
		{"sustain holds a latched key after sostenuto lifts",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), noteOff(0, 60), cc(0, 64, 127), cc(0, 66, 0), cc(0, 64, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"sostenuto holds a key after sustain lifts",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), cc(0, 64, 127), noteOff(0, 60), cc(0, 64, 0)},
			[]string{"on 0 60 100"}},
		{"second press does not latch more keys",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), noteOn(0, 64), cc(0, 66, 127), noteOff(0, 64)},
			[]string{"on 0 60 100", "on 0 64 100", "off 0 64"}},
		// [C] SFZ, matching the sforzando render: sforzando 1.982 keeps
		// both notes of a re-struck latched key until sostenuto lifts (two
		// voices after the second note off); sfizz keeps one voice at its
		// held level. [W] SF2 and DLS: FluidSynth, BASSMIDI and Gervill
		// renders (weight 4) keep the note, TiMidity (1) cuts it.
		{"retrigger of a latched key keeps both notes until sostenuto lifts",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), noteOff(0, 60), noteOn(0, 60), noteOff(0, 60), cc(0, 66, 0)},
			[]string{"on 0 60 100", "on 0 60 100", "off 0 60"}},
		{"retriggered latched key down at sostenuto lift keeps its new note",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), noteOff(0, 60), noteOn(0, 60), cc(0, 66, 0), noteOff(0, 60)},
			[]string{"on 0 60 100", "on 0 60 100", "pedal-off 0 60", "off 0 60"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, e := newRecSynth(t)
			if got := run(s, e, tc.msgs...); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("calls = %q, want %q", got, tc.want)
			}
		})
	}
}

// A key that went up under sustain before sostenuto went down. [C] SFZ
// (Wavetable.SostenutoHoldsSustained), matching the sforzando render:
// sforzando 1.982 holds it at -13.2 dB until sostenuto lifts, and sfizz at
// its held level; liquidsfz has no sostenuto. [U] SoundFont and DLS keep
// latching only the keys down: FluidSynth and Gervill release it at sustain
// up, TiMidity and BASSMIDI hold it.
func TestChannelSostenutoOfSustainedKey(t *testing.T) {
	msgs := []midi.Message{noteOn(0, 60), cc(0, 64, 127), noteOff(0, 60), cc(0, 66, 127), cc(0, 64, 0)}
	for _, tc := range []struct {
		holds         bool
		atSustainUp   []string
		atSostenutoUp []string
	}{
		{false, []string{"on 0 60 100", "off 0 60"}, []string{}},
		{true, []string{"on 0 60 100"}, []string{"off 0 60"}},
	} {
		s, e := newRecSynth(t)
		e.holdsSustained = tc.holds
		if got := run(s, e, msgs...); !reflect.DeepEqual(got, tc.atSustainUp) {
			t.Errorf("holds %v: calls to sustain up = %q, want %q", tc.holds, got, tc.atSustainUp)
		}
		if got := run(s, e, cc(0, 66, 0)); !reflect.DeepEqual(got, tc.atSostenutoUp) {
			t.Errorf("holds %v: calls at sostenuto up = %q, want %q", tc.holds, got, tc.atSostenutoUp)
		}
	}
}

func TestChannelModeMessages(t *testing.T) {
	cases := []struct {
		name string
		msgs []midi.Message
		want []string
	}{
		{"all sound off", []midi.Message{noteOn(0, 60), noteOn(0, 64), cc(0, 120, 0)},
			[]string{"on 0 60 100", "on 0 64 100", "sound-off 0"}},
		{"all sound off clears deferred offs",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), noteOff(0, 60), cc(0, 120, 0), cc(0, 64, 0)},
			[]string{"on 0 60 100", "sound-off 0"}},
		{"all sound off forgets keys down",
			[]midi.Message{noteOn(0, 60), cc(0, 120, 0), cc(0, 123, 0)},
			[]string{"on 0 60 100", "sound-off 0"}},
		{"all sound off leaves pedal state",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), cc(0, 120, 0), noteOn(0, 62), noteOff(0, 62)},
			[]string{"on 0 60 100", "sound-off 0", "on 0 62 100"}},
		{"all notes off", []midi.Message{noteOn(0, 60), noteOn(0, 64), cc(0, 123, 0)},
			[]string{"on 0 60 100", "on 0 64 100", "off 0 60", "off 0 64"}},
		{"all notes off only on its channel", []midi.Message{noteOn(0, 60), noteOn(1, 62), cc(0, 123, 0)},
			[]string{"on 0 60 100", "on 1 62 100", "off 0 60"}},
		{"all notes off honors sustain",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), cc(0, 123, 0)},
			[]string{"on 0 60 100"}},
		{"all notes off then pedal lift",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), cc(0, 123, 0), cc(0, 64, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"all notes off honors sostenuto",
			[]midi.Message{noteOn(0, 60), noteOn(0, 64), cc(0, 66, 127), cc(0, 123, 0)},
			[]string{"on 0 60 100", "on 0 64 100"}},
		{"omni off implies all notes off", []midi.Message{noteOn(0, 60), cc(0, 124, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"omni on implies all notes off", []midi.Message{noteOn(0, 60), cc(0, 125, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"mono on implies all notes off", []midi.Message{noteOn(0, 60), cc(0, 126, 1)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"poly on implies all notes off", []midi.Message{noteOn(0, 60), cc(0, 127, 0)},
			[]string{"on 0 60 100", "off 0 60"}},
		{"reset all controllers lifts sustain",
			[]midi.Message{cc(0, 64, 127), noteOn(0, 60), noteOff(0, 60), cc(0, 121, 0)},
			[]string{"on 0 60 100", "pressure-reset 0", "off 0 60"}},
		{"reset all controllers lifts sostenuto",
			[]midi.Message{noteOn(0, 60), cc(0, 66, 127), noteOff(0, 60), cc(0, 121, 0)},
			[]string{"on 0 60 100", "pressure-reset 0", "off 0 60"}},
		{"reset all controllers keeps sounding keys",
			[]midi.Message{noteOn(0, 60), cc(0, 121, 0)},
			[]string{"on 0 60 100", "pressure-reset 0"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, e := newRecSynth(t)
			if got := run(s, e, tc.msgs...); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("calls = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChannelResetAllControllers(t *testing.T) {
	s, e := newRecSynth(t)
	run(s, e,
		cc(2, 7, 40), cc(2, 10, 10), cc(2, 11, 20), cc(2, 1, 99), bend(2, 16383),
		cc(2, 101, 0), cc(2, 100, 0), cc(2, 6, 12),
		program(2, 5))
	run(s, e, cc(2, 121, 0))
	// The reverb send of 40 is the General MIDI default and stays.
	want := channelParams{volume: 40, expression: 127, pan: 10, modulation: 0, reverb: 40, bend: 0}
	got := e.params[2]
	if got.cc[1] != 0 || got.cc[11] != 127 || got.cc[7] != 40 || got.wheel != bendCenter {
		t.Errorf("raw controls after reset: cc1 %d cc11 %d cc7 %d wheel %d, want 0 127 40 %d",
			got.cc[1], got.cc[11], got.cc[7], got.wheel, bendCenter)
	}
	got.cc, got.wheel, got.bendRange = want.cc, 0, 0
	if got != want {
		t.Errorf("params = %+v, want %+v", got, want)
	}
	// The RPN is null again: data entry must not change the range.
	run(s, e, cc(2, 6, 1), bend(2, 16383))
	if got := e.params[2].bend; got != 12 {
		t.Errorf("bend after reset = %v, want the range 12 to stay and data entry to be ignored", got)
	}
	// The program is not part of the controller reset.
	if calls := run(s, e, cc(2, 121, 0)); slices.ContainsFunc(calls, func(c string) bool { return c == "program 2 0" }) {
		t.Errorf("reset all controllers changed the program: %q", calls)
	}
}

// TestChannelResetAllControllersRP015 checks CC 121 against each line of
// the DETAILS list of MMA RP-015, Response to Reset All Controllers
// (evidence S), one case per item of the list, paraphrased as in
// resetControllers. The synth has no channel modes, so the item that keeps
// them needs no check.
func TestChannelResetAllControllersRP015(t *testing.T) {
	s, e := newRecSynth(t)
	run(s, e,
		cc(3, 0, 1), cc(3, 32, 2), cc(3, 7, 40), cc(3, 10, 10), cc(3, 11, 20), cc(3, 1, 99),
		cc(3, 64, 127), cc(3, 65, 127), cc(3, 66, 127), cc(3, 67, 127),
		cc(3, 91, 11), cc(3, 92, 12), cc(3, 93, 13), cc(3, 94, 14), cc(3, 95, 15),
		cc(3, 70, 21), cc(3, 74, 25), cc(3, 79, 30),
		cc(3, 101, 0), cc(3, 100, 0), cc(3, 6, 12), // bend range 12.
		cc(3, 101, 0), cc(3, 100, 1), cc(3, 6, 0x60), // fine tuning +50 cents.
		cc(3, 101, 0), cc(3, 100, 2), cc(3, 6, 66), // coarse tuning +2.
		cc(3, 99, 5), cc(3, 98, 6), // an NRPN selected last.
		bend(3, 0), midi.NewChannelPressure(3, 90), midi.NewPolyPressure(3, 60, 80), program(3, 7))
	calls := run(s, e, cc(3, 121, 0))
	p := e.params[3]
	ccs := func(want map[uint8]uint8) string {
		for n := range uint8(128) {
			if w, ok := want[n]; ok && p.cc[n] != w {
				return fmt.Sprintf("cc %d = %d, want %d", n, p.cc[n], w)
			}
		}
		return ""
	}
	unless := func(ok bool, format string, args ...any) string {
		if ok {
			return ""
		}
		return fmt.Sprintf(format, args...)
	}
	programChanged := slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, "program 3") })
	cases := []struct{ line, problem string }{
		{"expression (CC 11) to 127", ccs(map[uint8]uint8{11: 127}) + unless(p.expression == 127, "expression = %d", p.expression)},
		{"modulation (CC 1) to 0", ccs(map[uint8]uint8{1: 0}) + unless(p.modulation == 0, "modulation = %d", p.modulation)},
		{"pedals CC 64 to 67 to 0", ccs(map[uint8]uint8{64: 0, 65: 0, 66: 0, 67: 0})},
		{"NRPN and RPN numbers CC 98 to 101 to null (127)",
			ccs(map[uint8]uint8{98: 127, 99: 127, 100: 127, 101: 127})},
		{"pitch bender to center", unless(p.wheel == bendCenter && p.bend == 0, "wheel %d, bend %v", p.wheel, p.bend)},
		{"channel pressure to 0", unless(p.pressure == 0, "channel pressure = %d", p.pressure)},
		{"poly pressure of all notes to 0", unless(slices.Contains(calls, "pressure-reset 3"), "calls %q", calls)},
		{"bank select CC 0 and 32 kept", ccs(map[uint8]uint8{0: 1, 32: 2})},
		{"volume CC 7 kept", ccs(map[uint8]uint8{7: 40}) + unless(p.volume == 40, "volume = %d", p.volume)},
		{"pan CC 10 kept", ccs(map[uint8]uint8{10: 10}) + unless(p.pan == 10, "pan = %d", p.pan)},
		{"program kept", unless(!programChanged, "calls %q", calls)},
		{"effect controllers CC 91 to 95 kept", ccs(map[uint8]uint8{91: 11, 92: 12, 93: 13, 94: 14, 95: 15})},
		{"sound controllers CC 70 to 79 kept", ccs(map[uint8]uint8{70: 21, 74: 25, 79: 30})},
		{"RPN and NRPN values kept",
			unless(p.bendRange == 12 && math.Abs(p.tuning-2.5) < 1e-9, "bend range %v, tuning %v; want 12 and 2.5", p.bendRange, p.tuning)},
	}
	for _, tc := range cases {
		if tc.problem != "" {
			t.Errorf("%s: %s", tc.line, tc.problem)
		}
	}
}

func program(ch, p uint8) midi.Message {
	return midi.Message{Status: midi.ProgramChange | midi.Status(ch), Data1: p}
}

func TestSynthResetRestoresChannelState(t *testing.T) {
	s, e := newRecSynth(t)
	run(s, e, cc(0, 64, 127), cc(0, 7, 10), bend(0, 0), cc(0, 101, 0), cc(0, 100, 0), cc(0, 6, 12), noteOn(0, 60), noteOff(0, 60))
	s.Reset()
	e.calls = nil
	got := run(s, e, noteOn(0, 60), noteOff(0, 60), cc(0, 101, 0), cc(0, 100, 0), cc(0, 6, 1))
	if want := []string{"on 0 60 100", "off 0 60"}; !reflect.DeepEqual(got, want) {
		t.Errorf("calls after Reset = %q, want %q (sustain must be off)", got, want)
	}
	// Default state is back: volume 100 and the 2 semitone range.
	run(s, e, cc(0, 101, 127), cc(0, 100, 127), bend(0, 16383))
	if p := e.params[0]; p.volume != 100 || p.bend != 1 {
		t.Errorf("params after Reset = %+v, want volume 100 and bend 1 (range set to 1 after Reset)", p)
	}
}

func TestSynthChannelMessagesApplyAtFrames(t *testing.T) {
	s, e := newRecSynth(t)
	for _, m := range []struct {
		frame int64
		msg   midi.Message
	}{{0, cc(0, 64, 127)}, {0, noteOn(0, 60)}, {100, noteOff(0, 60)}, {200, cc(0, 64, 0)}} {
		if err := s.Schedule(m.frame, m.msg); err != nil {
			t.Fatal(err)
		}
	}
	buf := audio.NewBuffer[float32](2, 150)
	if _, err := s.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	if got := countPrefix(e.calls, "off"); got != 0 {
		t.Errorf("note off reached the engine while the pedal was down: %q", e.calls)
	}
	buf = audio.NewBuffer[float32](2, 100)
	if _, err := s.ReadFrames(buf); err != nil {
		t.Fatal(err)
	}
	if got := countPrefix(e.calls, "off"); got != 1 {
		t.Errorf("note off count = %d after the pedal lifted, want 1: %q", got, e.calls)
	}
}
