package midi_test

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/synth/midi"
)

// item is a comparable form of midi.Input.
type item struct {
	msg   midi.Message
	sysex string
	err   error
}

func parseAll(p *midi.Parser, data []byte) []item {
	var out []item
	p.Parse(data, func(in midi.Input) bool {
		out = append(out, item{in.Message, string(in.SysEx), in.Err})
		return true
	})
	return out
}

func msgs(ms ...midi.Message) []item {
	var out []item
	for _, m := range ms {
		out = append(out, item{msg: m})
	}
	return out
}

// The parser receives as the MIDI 1.0 Detailed Specification describes:
// "Running Status" for repeated channel status, "System Real Time Messages"
// for realtime bytes, which may appear anywhere, even between the bytes of
// another message, and leave running status alone, with undefined F9 and FD
// ignored; "System Common Messages" for common messages, which cancel
// running status, with undefined F4 and F5 and their data ignored; and
// "System Exclusive Messages", ended by EOX or by any status byte other than
// a realtime one.
func TestParser(t *testing.T) {
	on := func(key uint8) midi.Message { return midi.NewNoteOn(0, key, 100) }
	clock := midi.Message{Status: midi.RealtimeClock}
	cases := []struct {
		name string
		in   []byte
		want []item
	}{
		{"channel messages", []byte{0x90, 60, 100, 0xC1, 5, 0xE2, 0, 64}, msgs(on(60), midi.NewProgramChange(1, 5), midi.NewPitchBend(2, 8192))},
		{"running status", []byte{0x90, 60, 100, 62, 100, 64, 100}, msgs(on(60), on(62), on(64))},
		{"running status for one data byte", []byte{0xC0, 1, 2, 3}, msgs(midi.NewProgramChange(0, 1), midi.NewProgramChange(0, 2), midi.NewProgramChange(0, 3))},
		{"realtime inside a message", []byte{0x90, 60, 0xF8, 100}, msgs(clock, on(60))},
		{"realtime between status and data", []byte{0x90, 0xFA, 60, 0xFC, 100}, msgs(midi.Message{Status: midi.RealtimeStart}, midi.Message{Status: midi.RealtimeStop}, on(60))},
		{"realtime keeps running status", []byte{0x90, 60, 100, 0xFE, 62, 100}, msgs(on(60), midi.Message{Status: midi.ActiveSensing}, on(62))},
		{"all realtime", []byte{0xF8, 0xFA, 0xFB, 0xFC, 0xFE, 0xFF}, msgs(
			clock, midi.Message{Status: midi.RealtimeStart}, midi.Message{Status: midi.RealtimeContinue},
			midi.Message{Status: midi.RealtimeStop}, midi.Message{Status: midi.ActiveSensing}, midi.Message{Status: midi.SystemReset})},
		{"undefined realtime is ignored", []byte{0x90, 0xF9, 60, 0xFD, 100}, msgs(on(60))},
		{"system common messages", []byte{0xF1, 0x23, 0xF2, 0x10, 0x20, 0xF3, 7, 0xF6}, msgs(
			midi.Message{Status: midi.MTCQuarterFrame, Data1: 0x23},
			midi.Message{Status: midi.SongPosition, Data1: 0x10, Data2: 0x20},
			midi.Message{Status: midi.SongSelect, Data1: 7},
			midi.Message{Status: midi.TuneRequest})},
		{"system common has no running status", []byte{0xF3, 7, 8, 9}, msgs(midi.Message{Status: midi.SongSelect, Data1: 7})},
		{"system common cancels channel running status", []byte{0x90, 60, 100, 0xF6, 62, 100}, msgs(on(60), midi.Message{Status: midi.TuneRequest})},
		{"undefined system common cancels running status", []byte{0x90, 60, 100, 0xF4, 62, 100}, msgs(on(60))},
		{"undefined F5 swallows its data", []byte{0xF5, 1, 2, 0x90, 60, 100}, msgs(on(60))},
		{"stray data bytes", []byte{1, 2, 3, 0x90, 60, 100}, msgs(on(60))},
		{"new status abandons an unfinished message", []byte{0x90, 60, 0xC0, 9}, msgs(midi.NewProgramChange(0, 9))},
		{"unfinished message then data completes the new one", []byte{0x90, 60, 0x91, 61, 100}, msgs(midi.NewNoteOn(1, 61, 100))},
		{"sysex", []byte{0xF0, 0x7E, 0x7F, 9, 1, 0xF7}, []item{{sysex: "\xF0\x7E\x7F\x09\x01\xF7"}}},
		{"empty sysex", []byte{0xF0, 0xF7}, []item{{sysex: "\xF0\xF7"}}},
		{"realtime inside sysex", []byte{0xF0, 1, 0xF8, 2, 0xF7}, append(msgs(clock), item{sysex: "\xF0\x01\x02\xF7"})},
		{"sysex cancels running status", []byte{0x90, 60, 100, 0xF0, 1, 0xF7, 62, 100}, append(msgs(on(60)), item{sysex: "\xF0\x01\xF7"})},
		{"status byte cuts sysex short", []byte{0xF0, 1, 2, 0x90, 60, 100}, msgs(on(60))},
		{"new sysex cuts sysex short", []byte{0xF0, 1, 0xF0, 2, 0xF7}, []item{{sysex: "\xF0\x02\xF7"}}},
		{"system common cuts sysex short", []byte{0xF0, 1, 0xF6}, msgs(midi.Message{Status: midi.TuneRequest})},
		{"stray end of exclusive", []byte{0xF7, 0x90, 60, 100}, msgs(on(60))},
		{"stray end of exclusive cancels running status", []byte{0x90, 60, 100, 0xF7, 62, 100}, msgs(on(60))},
		{"two sysex back to back", []byte{0xF0, 1, 0xF7, 0xF0, 2, 0xF7}, []item{{sysex: "\xF0\x01\xF7"}, {sysex: "\xF0\x02\xF7"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p midi.Parser
			got := parseAll(&p, tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestParserSysExLimit(t *testing.T) {
	// MaxSysEx 6 allows F0, four data bytes and F7.
	cases := []struct {
		name string
		in   []byte
		want []item
	}{
		{"at the limit", []byte{0xF0, 1, 2, 3, 4, 0xF7}, []item{{sysex: "\xF0\x01\x02\x03\x04\xF7"}}},
		{"over the limit is reported once and dropped", []byte{0xF0, 1, 2, 3, 4, 5, 6, 7, 0xF7}, []item{{err: midi.ErrSysExTooLong}}},
		{"parsing continues after the dropped message", []byte{0xF0, 1, 2, 3, 4, 5, 0xF7, 0x90, 60, 100, 0xF0, 1, 0xF7},
			[]item{{err: midi.ErrSysExTooLong}, {msg: midi.NewNoteOn(0, 60, 100)}, {sysex: "\xF0\x01\xF7"}}},
		{"status byte ends the dropped message", []byte{0xF0, 1, 2, 3, 4, 5, 0x90, 60, 100}, []item{{err: midi.ErrSysExTooLong}, {msg: midi.NewNoteOn(0, 60, 100)}}},
		{"realtime passes while dropping", []byte{0xF0, 1, 2, 3, 4, 5, 0xF8, 6, 0xF7}, []item{{err: midi.ErrSysExTooLong}, {msg: midi.Message{Status: midi.RealtimeClock}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := midi.Parser{MaxSysEx: 6}
			got := parseAll(&p, tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestParserDefaultSysExLimit(t *testing.T) {
	var p midi.Parser
	big := append([]byte{0xF0}, bytes.Repeat([]byte{1}, midi.DefaultMaxSysEx-2)...)
	big = append(big, 0xF7)
	got := parseAll(&p, big)
	if len(got) != 1 || len(got[0].sysex) != midi.DefaultMaxSysEx {
		t.Fatalf("message of exactly the default limit: %d items", len(got))
	}
	big = append(big[:len(big)-1], 1, 0xF7)
	got = parseAll(&p, big)
	if len(got) != 1 || !errors.Is(got[0].err, midi.ErrSysExTooLong) {
		t.Errorf("message over the default limit: %+v", got)
	}
}

func TestParserYieldStopsAndReset(t *testing.T) {
	var p midi.Parser
	n := 0
	p.Parse([]byte{0xF8, 0xF8, 0xF8}, func(midi.Input) bool { n++; return n < 2 })
	if n != 2 {
		t.Errorf("yield called %d times, want 2", n)
	}
	p.Parse([]byte{0x90, 60}, func(midi.Input) bool { return true })
	p.Reset()
	if got := parseAll(&p, []byte{100, 0xF0, 1}); len(got) != 0 {
		t.Errorf("after Reset got %+v", got)
	}
	p.Reset()
	if got := parseAll(&p, []byte{2, 0xF7}); len(got) != 0 {
		t.Errorf("Reset did not end sysex: %+v", got)
	}
}

func TestParserSysExOwnedByCaller(t *testing.T) {
	var p midi.Parser
	var first []byte
	p.Parse([]byte{0xF0, 1, 0xF7, 0xF0, 2, 0xF7}, func(in midi.Input) bool {
		if first == nil {
			first = in.SysEx
		}
		return true
	})
	if !bytes.Equal(first, []byte{0xF0, 1, 0xF7}) {
		t.Errorf("first message changed to %x", first)
	}
}

// TestParserEncoderRoundTrip checks that the parser reads back what the
// encoder writes, with and without running status.
func TestParserEncoderRoundTrip(t *testing.T) {
	stream := []midi.Message{
		midi.NewNoteOn(0, 60, 100), midi.NewNoteOn(0, 62, 100), midi.NewNoteOff(0, 60, 0),
		{Status: midi.RealtimeClock}, midi.NewProgramChange(3, 40), midi.NewProgramChange(3, 41),
		midi.NewPitchBend(3, 100), midi.NewPitchBend(3, 16383), midi.NewSongPosition(1000),
		{Status: midi.TuneRequest}, midi.NewControlChange(3, midi.CCAllNotesOff, 0),
		midi.NewChannelPressure(3, 9), midi.NewPolyPressure(3, 1, 2), {Status: midi.SystemReset},
	}
	sx := []byte{0xF0, 0x43, 0x10, 0x4C, 0xF7}
	for _, running := range []bool{false, true} {
		var e midi.Encoder
		var buf []byte
		for _, m := range stream {
			if running {
				buf = e.Append(buf, m)
			} else {
				buf = m.Append(buf)
			}
		}
		buf = e.AppendSysEx(buf, sx)
		buf = e.Append(buf, stream[0])
		var p midi.Parser
		want := append(msgs(stream...), item{sysex: string(sx)})
		want = append(want, msgs(stream[0])...)
		if got := parseAll(&p, buf); !reflect.DeepEqual(got, want) {
			t.Errorf("running=%v: got %+v\nwant %+v", running, got, want)
		}
	}
}

func FuzzParser(f *testing.F) {
	f.Add([]byte{0x90, 60, 0xF8, 100, 62, 100, 0xF0, 1, 2, 0xF7, 0xF2, 1, 2, 0xFF})
	f.Add([]byte{0xF0, 1, 2, 3, 0x80, 1, 0xF6, 0xF4, 5, 0xF7})
	f.Fuzz(func(t *testing.T, data []byte) {
		whole := midi.Parser{MaxSysEx: 8}
		want := parseAll(&whole, data)
		for _, in := range want {
			switch {
			case in.err != nil:
			case in.sysex != "":
				if !midi.ValidSysEx([]byte(in.sysex)) || len(in.sysex) > 8 {
					t.Fatalf("bad sysex %x", in.sysex)
				}
			case !in.msg.Valid():
				t.Fatalf("invalid message %+v", in.msg)
			}
		}
		// Feeding in two parts must give the same items as feeding at once.
		for cut := range len(data) + 1 {
			split := midi.Parser{MaxSysEx: 8}
			got := parseAll(&split, data[:cut])
			got = append(got, parseAll(&split, data[cut:])...)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("split at %d: got %+v, want %+v", cut, got, want)
			}
		}
	})
}
