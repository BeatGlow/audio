// Package midi reads and writes MIDI 1.0 messages, Standard MIDI Files and
// RIFF MIDI (RMI) files, and schedules the events of a file to output
// frames.
//
// It has no audio dependencies. [github.com/BeatGlow/audio/synth] renders
// the messages, and [github.com/BeatGlow/audio/media/sequencer/midi] plays
// Standard MIDI and RMI files through [github.com/BeatGlow/audio/media].
//
// # Messages
//
// [Message] holds one channel, system common or system realtime message,
// and [Parser] splits a MIDI 1.0 byte stream into messages with running
// status, as a receiver does. [Encoder] writes them back.
//
// The New functions, such as [NewNoteOn], build channel messages on a
// zero-based channel, and channels above 15 wrap. They keep data bytes as
// given and do not mask them to 7 bits: a data byte above 0x7F makes an
// invalid message, which [Message.Valid] reports and [Message.Append]
// skips. [NewPitchBend] and [NewSongPosition] split a 14-bit value and drop
// its higher bits.
//
// # Files
//
// [ReadFile] reads a Standard MIDI File and [WriteFile] writes one.
// [ReadRMI] reads the Standard MIDI File, the INFO text and the embedded DLS
// collection of an RMI file; this package does not write RMI files.
//
// # Scheduling
//
// [File.Schedule] turns the tracks of a file into [FrameMessage] values at
// output frames. Each rule below carries its source: S for the
// specification, W for the agreement of weighted reference implementations,
// C for a choice of the maintainers where the specification is silent or
// the references split, and U where neither settles it.
//
// Ticks become frames through the tempo map, using exact integer arithmetic
// (S, SMF 1.0 "Header chunk" and "Meta events"). Tempo events from any track
// apply to all tracks. For an SMPTE division the tempo is ignored and ticks
// map to seconds through the frame rate; the -29 rate means 29.97 frames per
// second, 30000/1001 (S).
//
// Events at one tick keep track order, then file order within a track (W,
// the event lists and renders of the weighted references; SMF 1.0 does not
// order events of one tick across tracks). A program change, controller or
// system exclusive message in a later track therefore follows a note on of
// an earlier track.
//
// One exception (C, maintainers' choice (#252)): a note off that ends a
// note started before this tick goes before the first note on of the tick,
// so a note off in one track precedes a note on of the same key in an
// earlier track and the key retriggers instead of being cut. A note off that
// ends a note started at this tick in its own track is not moved, so a
// zero-length note on then note off stays in that order. A moved note off
// takes along the events of its own track that come before it and before
// that track's first note on at this tick, so file order holds for them.
//
// A system exclusive event becomes a [FrameMessage] with SysEx set to a copy
// of the complete message, 0xF0 to 0xF7. A message split into packets is
// joined (S, SMF 1.0 "Sysex events"): an F0 event that does not end in 0xF7
// starts it, and the F7 events of the same track that follow append their
// bytes until one carries the 0xF7. The joined message goes out at the
// frame of that last packet. As on the wire (MIDI 1.0, "System Exclusive"),
// a channel message or a new F0 event between packets ends the message
// unfinished, and it is dropped; meta events are not transmitted and do not.
// A complete F0 event with data bytes above 0x7F is dropped too.
//
// An F7 event outside a split message is an escape, and its bytes are
// transmitted (S, SMF 1.0 "Sysex events": an F7 event without a preceding
// F0 packet "should be presumed" to be an escape, which may carry system
// realtime messages, song position or select, MIDI Time Code and other
// bytes). The bytes go out as they would on the wire: a receiver ([Parser],
// MIDI 1.0 rules) turns them into the messages they hold, all at the frame
// of the event. The parser starts without running status for each escape,
// as SMF 1.0 says system exclusive and meta events cancel running status,
// so data bytes before the first status byte are dropped. The weighted
// players drop escaped bytes instead; the specification text decides here.
//
// A format 2 file holds independent sequences (C, maintainers' choice
// (#192); SMF 1.0 defines no playback order for them). Schedule plays them
// one after another in track order: a track starts at the frame where the
// previous one ended, the frame of that track's last event, so a trailing
// end of track event sets the length. Each track has its own tempo map
// that starts from the default of 120 beats per minute, and tempo events do
// not carry over to the next track. Messages keep the index of their track.
// Same-tick ordering applies inside each track.
//
// A division of zero ticks per quarter note, an SMPTE division with zero
// ticks per frame and an SMPTE rate other than -24, -25, -29 and -30 are
// errors wrapping [ErrFormat] (U: SMF 1.0 does not allow them and gives no
// rule for reading them, and the references disagree).
package midi
