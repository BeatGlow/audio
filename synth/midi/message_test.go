package midi_test

import (
	"bytes"
	"testing"

	"github.com/BeatGlow/audio/synth/midi"
)

// The wire bytes and lengths follow the MIDI 1.0 Detailed Specification:
// the summary tables of status bytes, channel voice messages, system common
// messages and system real time messages, with the LSB first for "Pitch
// Bend Change" and "Song Position Pointer". Status bytes F4, F5, F9 and FD
// are undefined there, and F0 starts system exclusive data rather than a
// message.
func TestMessageValidAndLength(t *testing.T) {
	cases := []struct {
		name  string
		m     midi.Message
		valid bool
		wire  []byte
	}{
		{"note off", midi.NewNoteOff(2, 60, 64), true, []byte{0x82, 60, 64}},
		{"note on", midi.NewNoteOn(15, 127, 1), true, []byte{0x9F, 127, 1}},
		{"poly pressure", midi.NewPolyPressure(0, 10, 20), true, []byte{0xA0, 10, 20}},
		{"control change", midi.NewControlChange(1, 7, 100), true, []byte{0xB1, 7, 100}},
		{"all notes off is a control change", midi.NewControlChange(1, midi.CCAllNotesOff, 0), true, []byte{0xB1, 123, 0}},
		{"program change", midi.NewProgramChange(9, 33), true, []byte{0xC9, 33}},
		{"channel pressure", midi.NewChannelPressure(4, 90), true, []byte{0xD4, 90}},
		{"pitch bend", midi.NewPitchBend(0, 8192), true, []byte{0xE0, 0, 64}},
		{"mtc quarter frame", midi.Message{Status: midi.MTCQuarterFrame, Data1: 0x45}, true, []byte{0xF1, 0x45}},
		{"song position", midi.NewSongPosition(0x1234 & 0x3FFF), true, []byte{0xF2, 0x34, 0x24}},
		{"song select", midi.Message{Status: midi.SongSelect, Data1: 3}, true, []byte{0xF3, 3}},
		{"tune request", midi.Message{Status: midi.TuneRequest}, true, []byte{0xF6}},
		{"lone end of exclusive", midi.Message{Status: midi.EndOfExclusive}, false, nil},
		{"clock", midi.Message{Status: midi.RealtimeClock}, true, []byte{0xF8}},
		{"start", midi.Message{Status: midi.RealtimeStart}, true, []byte{0xFA}},
		{"continue", midi.Message{Status: midi.RealtimeContinue}, true, []byte{0xFB}},
		{"stop", midi.Message{Status: midi.RealtimeStop}, true, []byte{0xFC}},
		{"active sensing", midi.Message{Status: midi.ActiveSensing}, true, []byte{0xFE}},
		{"system reset", midi.Message{Status: midi.SystemReset}, true, []byte{0xFF}},
		{"sysex start is not a message", midi.Message{Status: 0xF0}, false, nil},
		{"undefined F4", midi.Message{Status: 0xF4}, false, nil},
		{"undefined F5", midi.Message{Status: 0xF5}, false, nil},
		{"undefined F9", midi.Message{Status: 0xF9}, false, nil},
		{"undefined FD", midi.Message{Status: 0xFD}, false, nil},
		{"data byte as status", midi.Message{Status: 0x40}, false, nil},
		{"data1 too high", midi.Message{Status: 0x90, Data1: 0x80}, false, nil},
		{"data2 too high", midi.Message{Status: 0x90, Data1: 1, Data2: 0x80}, false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.m.Valid(); got != tc.valid {
				t.Errorf("Valid = %v, want %v", got, tc.valid)
			}
			if got := tc.m.Append(nil); !bytes.Equal(got, tc.wire) {
				t.Errorf("Bytes = %x, want %x", got, tc.wire)
			}
			if got := tc.m.Len(); got != len(tc.wire) {
				t.Errorf("Len = %d, want %d", got, len(tc.wire))
			}
			if tc.valid {
				if got := 1 + midi.DataLen(tc.m.Status); got != len(tc.wire) {
					t.Errorf("DataLen+1 = %d, want %d", got, len(tc.wire))
				}
			}
		})
	}
}

// Status bytes 0x80 to 0xEF carry the channel in the low nibble, and system
// status bytes have none (MIDI 1.0, summary of status bytes).
func TestMessageClassification(t *testing.T) {
	if k := midi.NewNoteOn(5, 1, 1).Kind(); k != midi.NoteOn {
		t.Errorf("channel Kind = %#x", k)
	}
	if k := (midi.Message{Status: midi.RealtimeClock}).Kind(); k != midi.RealtimeClock {
		t.Errorf("system Kind = %#x", k)
	}
	if ch := midi.NewNoteOn(5, 1, 1).Channel(); ch != 5 {
		t.Errorf("Channel = %d", ch)
	}
	if ch := midi.NewNoteOn(21, 1, 1).Channel(); ch != 5 {
		t.Errorf("wrapped Channel = %d", ch)
	}
	// A system message has no channel, so Channel returns 0 rather than the
	// low nibble of the status byte (C: the documented zero value).
	for _, s := range []midi.Status{midi.SongSelect, midi.RealtimeStop, midi.SystemReset} {
		if ch := (midi.Message{Status: s}).Channel(); ch != 0 {
			t.Errorf("%#x Channel = %d, want 0", s, ch)
		}
	}
	for _, cc := range []midi.Controller{119, 120, 127} {
		m := midi.NewControlChange(0, cc, 0)
		if got, want := m.IsChannelMode(), cc >= 120; got != want {
			t.Errorf("controller %d IsChannelMode = %v", cc, got)
		}
	}
	if midi.NewNoteOn(0, 1, 1).IsChannelMode() {
		t.Error("note on is not a channel mode message")
	}
	if !(midi.Message{Status: midi.RealtimeStop}).IsRealtime() || (midi.Message{Status: midi.TuneRequest}).IsRealtime() {
		t.Error("IsRealtime wrong")
	}
	if v := midi.NewPitchBend(3, 0x2ABC).Value14(); v != 0x2ABC {
		t.Errorf("pitch bend value = %#x", v)
	}
	if v := midi.NewSongPosition(16383).Value14(); v != 16383 {
		t.Errorf("song position value = %d", v)
	}
}

// A transmitter may omit a repeated channel status byte (MIDI 1.0, "Running
// Status").
func TestEncoderRunningStatus(t *testing.T) {
	on := func(key uint8) midi.Message { return midi.NewNoteOn(0, key, 100) }
	steps := []struct {
		name string
		m    midi.Message
		want []byte
	}{
		{"first message has a status", on(60), []byte{0x90, 60, 100}},
		{"same status is dropped", on(62), []byte{62, 100}},
		{"realtime keeps running status", midi.Message{Status: midi.RealtimeClock}, []byte{0xF8}},
		{"after realtime still dropped", on(64), []byte{64, 100}},
		{"other channel needs a status", midi.NewNoteOn(1, 64, 100), []byte{0x91, 64, 100}},
		{"one data byte message", midi.NewProgramChange(1, 5), []byte{0xC1, 5}},
		{"one data byte message repeated", midi.NewProgramChange(1, 6), []byte{6}},
		{"system common cancels", midi.Message{Status: midi.TuneRequest}, []byte{0xF6}},
		{"status again after system common", midi.NewProgramChange(1, 7), []byte{0xC1, 7}},
		{"invalid appends nothing", midi.Message{Status: 0xF4}, nil},
		{"invalid kept running status", midi.NewProgramChange(1, 8), []byte{8}},
	}
	var e midi.Encoder
	for _, s := range steps {
		if got := e.Append(nil, s.m); !bytes.Equal(got, s.want) {
			t.Errorf("%s: got %x, want %x", s.name, got, s.want)
		}
	}
	e.Reset()
	if got := e.Append(nil, midi.NewProgramChange(1, 9)); !bytes.Equal(got, []byte{0xC1, 9}) {
		t.Errorf("after Reset: %x", got)
	}
}

// System exclusive and system common messages cancel running status, so the
// next channel message sends its status again (MIDI 1.0, "Running Status").
func TestEncoderSysExCancelsRunningStatus(t *testing.T) {
	var e midi.Encoder
	e.Append(nil, midi.NewNoteOn(0, 60, 100))
	sx := []byte{0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7}
	if got := e.AppendSysEx(nil, sx); !bytes.Equal(got, sx) {
		t.Errorf("sysex = %x", got)
	}
	if got := e.Append(nil, midi.NewNoteOn(0, 62, 100)); !bytes.Equal(got, []byte{0x90, 62, 100}) {
		t.Errorf("after sysex = %x", got)
	}
	if got := e.AppendSysEx([]byte{1}, []byte{0xF0, 0x80, 0xF7}); !bytes.Equal(got, []byte{1}) {
		t.Errorf("invalid sysex appended %x", got)
	}
}

// A system exclusive message is F0, data bytes of 0x00 to 0x7F, and F7
// (MIDI 1.0, "System Exclusive Messages").
func TestValidSysEx(t *testing.T) {
	cases := []struct {
		data []byte
		want bool
	}{
		{[]byte{0xF0, 0xF7}, true},
		{[]byte{0xF0, 1, 2, 0xF7}, true},
		{nil, false},
		{[]byte{0xF0}, false},
		{[]byte{0xF7}, false},
		{[]byte{0xF0, 1, 2}, false},
		{[]byte{1, 2, 0xF7}, false},
		{[]byte{0xF0, 0x90, 0xF7}, false},
		{[]byte{0xF0, 0xF7, 0xF7}, false},
	}
	for _, tc := range cases {
		if got := midi.ValidSysEx(tc.data); got != tc.want {
			t.Errorf("ValidSysEx(%x) = %v", tc.data, got)
		}
	}
}

// The constructors keep data bytes as given; one above 0x7F makes a message
// that is not valid and is not written (MIDI 1.0: data bytes have the top
// bit clear).
func TestConstructorsKeepDataBytes(t *testing.T) {
	m := midi.NewNoteOn(0, 0x80, 100)
	if m.Data1 != 0x80 || m.Valid() || m.Append(nil) != nil {
		t.Errorf("NewNoteOn(0, 0x80, 100) = %+v valid %v wire %x, want Data1 0x80, invalid and nothing written", m, m.Valid(), m.Append(nil))
	}
}
