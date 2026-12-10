package midi

// Status is a MIDI 1.0 status byte, or the status nibble of a channel
// message with the channel bits clear (MIDI 1.0 Detailed Specification,
// "Summary of MIDI Messages").
type Status uint8

// Status nibbles of the MIDI 1.0 channel voice messages.
const (
	NoteOff         Status = 0x80
	NoteOn          Status = 0x90
	PolyPressure    Status = 0xA0
	ControlChange   Status = 0xB0
	ProgramChange   Status = 0xC0
	ChannelPressure Status = 0xD0
	PitchBend       Status = 0xE0
)

// Status bytes of the system messages. [Message.Kind] returns these for
// system messages. SysExStart is not a [Message]: system exclusive data
// travels as a byte slice, see [Parser] and [ValidSysEx].
const (
	SysExStart       Status = 0xF0
	MTCQuarterFrame  Status = 0xF1
	SongPosition     Status = 0xF2
	SongSelect       Status = 0xF3
	TuneRequest      Status = 0xF6
	EndOfExclusive   Status = 0xF7
	RealtimeClock    Status = 0xF8
	RealtimeStart    Status = 0xFA
	RealtimeContinue Status = 0xFB
	RealtimeStop     Status = 0xFC
	ActiveSensing    Status = 0xFE
	SystemReset      Status = 0xFF
)

// Controller is the controller number of a control change message, its
// first data byte (MIDI 1.0 Detailed Specification, "Control Change").
type Controller uint8

// Controller numbers of common control change messages (MIDI 1.0 Detailed
// Specification, "Controller Numbers" table).
const (
	CCModulation   Controller = 1
	CCDataEntryMSB Controller = 6
	CCVolume       Controller = 7
	CCPan          Controller = 10
	CCExpression   Controller = 11
	CCDataEntryLSB Controller = 38
	CCSustain      Controller = 64
	CCSostenuto    Controller = 66
	CCReverbSend   Controller = 91 // Effects 1 depth.
	CCChorusSend   Controller = 93 // Effects 3 depth.
	CCNRPNLSB      Controller = 98
	CCNRPNMSB      Controller = 99
	CCRPNLSB       Controller = 100
	CCRPNMSB       Controller = 101
)

// Controller numbers of the channel mode messages, which are control change
// messages with a controller number of 120 or more.
const (
	CCAllSoundOff         Controller = 120
	CCResetAllControllers Controller = 121
	CCLocalControl        Controller = 122
	CCAllNotesOff         Controller = 123
	CCOmniOff             Controller = 124
	CCOmniOn              Controller = 125
	CCMonoOn              Controller = 126
	CCPolyOn              Controller = 127
)

// Message is one MIDI 1.0 message of fixed length: a channel voice or channel
// mode message, or a system common or system realtime message other than
// system exclusive. It holds a status byte and its data bytes. Data bytes a
// message does not use are zero.
type Message struct {
	Status       Status
	Data1, Data2 uint8
}

// Kind returns the status nibble of a channel message, such as [NoteOn], and
// the whole status byte of a system message, such as [RealtimeClock].
func (m Message) Kind() Status {
	if m.Status >= 0xF0 {
		return m.Status
	}
	return m.Status & 0xF0
}

// Channel returns the zero-based channel of a channel message. A system
// message has no channel, and Channel returns 0 for it: check
// [Message.IsChannel] to tell it from channel 0.
func (m Message) Channel() uint8 {
	if m.Status >= 0xF0 {
		return 0
	}
	return uint8(m.Status & 0x0F)
}

// IsChannel reports whether m has a channel voice status.
func (m Message) IsChannel() bool { return m.Status >= 0x80 && m.Status < 0xF0 }

// IsChannelMode reports whether m is a channel mode message: a control
// change of controller 120 to 127.
func (m Message) IsChannelMode() bool {
	return m.Kind() == ControlChange && Controller(m.Data1) >= CCAllSoundOff
}

// IsRealtime reports whether m is a system realtime message. Realtime
// messages may appear between the bytes of any other message.
func (m Message) IsRealtime() bool { return m.Status >= RealtimeClock }

// Value14 returns the 14-bit value of a pitch bend or song position
// message, with Data1 as the low seven bits.
func (m Message) Value14() uint16 { return uint16(m.Data2)<<7 | uint16(m.Data1) }

// Valid reports whether m is a defined message with 7-bit data bytes. The
// undefined status bytes 0xF4, 0xF5, 0xF9 and 0xFD are not valid, and nor is
// 0xF0 or 0xF7, which start and end system exclusive data.
func (m Message) Valid() bool {
	if m.Data1 >= 0x80 || m.Data2 >= 0x80 {
		return false
	}
	switch {
	case m.Status < 0x80:
		return false
	case m.Status < 0xF0:
		return true
	}
	switch m.Status {
	case MTCQuarterFrame, SongPosition, SongSelect, TuneRequest,
		RealtimeClock, RealtimeStart, RealtimeContinue, RealtimeStop, ActiveSensing, SystemReset:
		return true
	}
	return false
}

// DataLen returns the number of data bytes that follow a status byte, or
// zero for a byte that is not a status byte or has no fixed data length.
func DataLen(status Status) int {
	switch status & 0xF0 {
	case ProgramChange, ChannelPressure:
		return 1
	case NoteOff, NoteOn, PolyPressure, ControlChange, PitchBend:
		return 2
	case 0xF0:
		switch status {
		case MTCQuarterFrame, SongSelect:
			return 1
		case SongPosition:
			return 2
		}
	}
	return 0
}

// NewNoteOff returns a note off message on a zero-based channel. Channels
// above 15 wrap.
func NewNoteOff(ch, key, velocity uint8) Message {
	return Message{NoteOff | Status(ch&0x0F), key, velocity}
}

// NewNoteOn returns a note on message.
func NewNoteOn(ch, key, velocity uint8) Message {
	return Message{NoteOn | Status(ch&0x0F), key, velocity}
}

// NewPolyPressure returns a polyphonic key pressure message.
func NewPolyPressure(ch, key, pressure uint8) Message {
	return Message{PolyPressure | Status(ch&0x0F), key, pressure}
}

// NewControlChange returns a control change message. Controllers 120 to 127
// make it a channel mode message, see the CC constants.
func NewControlChange(ch uint8, controller Controller, value uint8) Message {
	return Message{ControlChange | Status(ch&0x0F), uint8(controller), value}
}

// NewProgramChange returns a program change message.
func NewProgramChange(ch, program uint8) Message {
	return Message{ProgramChange | Status(ch&0x0F), program, 0}
}

// NewChannelPressure returns a channel pressure message.
func NewChannelPressure(ch, pressure uint8) Message {
	return Message{ChannelPressure | Status(ch&0x0F), pressure, 0}
}

// NewPitchBend returns a pitch bend message. The value has 14 bits, 8192 is
// the center, and higher bits are dropped.
func NewPitchBend(ch uint8, value uint16) Message {
	return Message{PitchBend | Status(ch&0x0F), uint8(value & 0x7F), uint8(value >> 7 & 0x7F)}
}

// NewSongPosition returns a song position pointer message counting MIDI
// beats of six clocks. The value has 14 bits and higher bits are dropped.
func NewSongPosition(beats uint16) Message {
	return Message{SongPosition, uint8(beats & 0x7F), uint8(beats >> 7 & 0x7F)}
}

// Len returns the number of bytes of m on the wire: one status byte and the
// data bytes of its status. It is zero for an invalid message.
func (m Message) Len() int {
	if !m.Valid() {
		return 0
	}
	return 1 + DataLen(m.Status)
}

// Append appends the wire form of m without running status to dst. An
// invalid message appends nothing.
func (m Message) Append(dst []byte) []byte {
	if !m.Valid() {
		return dst
	}
	status := byte(m.Status)
	switch DataLen(m.Status) {
	case 0:
		return append(dst, status)
	case 1:
		return append(dst, status, m.Data1)
	}
	return append(dst, status, m.Data1, m.Data2)
}

// Encoder appends messages to a byte stream and drops the status byte of a
// channel message that repeats the status of the previous one (running
// status). The zero value is ready to use and starts a fresh stream.
//
// System common messages and system exclusive data cancel running status;
// system realtime messages leave it alone.
type Encoder struct {
	running Status
}

// Reset forgets the running status, as at the start of a new stream.
func (e *Encoder) Reset() { e.running = 0 }

// Append appends m to dst, leaving out the status byte when running status
// allows. An invalid message appends nothing and keeps the running status.
func (e *Encoder) Append(dst []byte, m Message) []byte {
	if !m.Valid() {
		return dst
	}
	switch {
	case m.IsChannel():
		if m.Status == e.running {
			if DataLen(m.Status) == 1 {
				return append(dst, m.Data1)
			}
			return append(dst, m.Data1, m.Data2)
		}
		e.running = m.Status
	case !m.IsRealtime():
		e.running = 0
	}
	return m.Append(dst)
}

// AppendSysEx appends a system exclusive message to dst and cancels running
// status. Data that is not a [ValidSysEx] message appends nothing.
func (e *Encoder) AppendSysEx(dst, data []byte) []byte {
	if !ValidSysEx(data) {
		return dst
	}
	e.running = 0
	return append(dst, data...)
}

// ValidSysEx reports whether data is one complete system exclusive message:
// 0xF0, any number of 7-bit data bytes and a closing 0xF7.
func ValidSysEx(data []byte) bool {
	n := len(data)
	if n < 2 || Status(data[0]) != SysExStart || Status(data[n-1]) != EndOfExclusive {
		return false
	}
	for _, b := range data[1 : n-1] {
		if b >= 0x80 {
			return false
		}
	}
	return true
}
