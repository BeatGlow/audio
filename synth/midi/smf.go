package midi

import (
	"errors"
	"strings"
)

// ErrFormat reports malformed Standard MIDI File data.
var ErrFormat = errors.New("midi: invalid Standard MIDI File")

// ErrSampleRate reports a sample rate that [File.Schedule] cannot use.
var ErrSampleRate = errors.New("midi: invalid sample rate")

// Division is the time division of a Standard MIDI File header. A positive
// value counts ticks per quarter note.
//
// When the top bit of the header field is set the division is SMPTE based:
// SMPTEFormat holds the negative frames per second and TicksPerFrame the
// resolution within a frame, and TicksPerQuarter is zero.
type Division struct {
	TicksPerQuarter uint16

	// SMPTEFormat is the negative frames per second of an SMPTE division:
	// -24, -25, -29 (29.97 drop frame) or -30. Zero means the division
	// counts ticks per quarter note, as in TicksPerQuarter.
	SMPTEFormat int8

	// TicksPerFrame is the number of ticks per SMPTE frame. It is zero for a
	// division counted in ticks per quarter note.
	TicksPerFrame uint8
}

// IsSMPTE reports whether d counts ticks per SMPTE frame.
func (d Division) IsSMPTE() bool { return d.SMPTEFormat != 0 }

// FileFormat is the format field of a Standard MIDI File header (S: SMF
// 1.0, "Header Chunks").
type FileFormat uint16

// The file formats SMF 1.0 defines ("Header Chunks").
const (
	// FormatSingle is format 0: one multi-channel track.
	FormatSingle FileFormat = 0
	// FormatMulti is format 1: simultaneous tracks of one sequence.
	FormatMulti FileFormat = 1
	// FormatSequential is format 2: independent single-track sequences.
	FormatSequential FileFormat = 2
)

// File is a parsed Standard MIDI File.
type File struct {
	Format   FileFormat
	Division Division
	Tracks   []Track
}

// Track holds the events of one MTrk chunk in file order.
type Track struct {
	Events []Event
}

// Event is one track event at an absolute tick from the start of its track.
// Exactly one of Message, Meta and SysEx is set: Meta is non-nil for meta
// events and SysEx is non-nil for system exclusive events.
type Event struct {
	Tick    int64
	Message Message
	Meta    *Meta
	SysEx   []byte
}

// Meta is a meta event.
type Meta struct {
	Type MetaType
	Data []byte
}

// Text returns the data of a text meta event as a string: UTF-8 when valid,
// Latin-1 otherwise, without trailing NUL bytes and spaces.
func (m Meta) Text() string {
	return strings.TrimRight(infoText(m.Data), "\x00 ")
}

// MetaType is the type byte of a meta event, the byte after 0xFF.
type MetaType uint8

// The meta event types of SMF 1.0 (S: Standard MIDI Files 1.0,
// "Meta-Events"). Types 0x08 to 0x0F are reserved for text events, and a
// reader skips meta events of a type it does not know.
const (
	MetaSequenceNumber    MetaType = 0x00 // Sequence Number.
	MetaText              MetaType = 0x01 // Text Event.
	MetaCopyright         MetaType = 0x02 // Copyright Notice.
	MetaTrackName         MetaType = 0x03 // Sequence/Track Name.
	MetaInstrumentName    MetaType = 0x04 // Instrument Name.
	MetaLyric             MetaType = 0x05 // Lyric.
	MetaMarker            MetaType = 0x06 // Marker.
	MetaCuePoint          MetaType = 0x07 // Cue Point.
	MetaChannelPrefix     MetaType = 0x20 // MIDI Channel Prefix.
	MetaEndOfTrack        MetaType = 0x2F // End of Track.
	MetaTempo             MetaType = 0x51 // Set Tempo.
	MetaSMPTEOffset       MetaType = 0x54 // SMPTE Offset.
	MetaTimeSignature     MetaType = 0x58 // Time Signature.
	MetaKeySignature      MetaType = 0x59 // Key Signature.
	MetaSequencerSpecific MetaType = 0x7F // Sequencer-Specific Meta-Event.
)

// FrameMessage is a MIDI message at an exact output frame. Message is a
// channel message, or, from an F7 escape, also a system common or system
// realtime message (see [File.Schedule]).
type FrameMessage struct {
	Frame   int64
	Track   int
	Message Message
	// SysEx is a complete system exclusive message, starting with 0xF0
	// and ending with 0xF7, when the event is one; Message is then zero.
	SysEx []byte
}
