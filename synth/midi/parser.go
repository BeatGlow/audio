package midi

import "errors"

// DefaultMaxSysEx is the system exclusive size limit of a [Parser] whose
// MaxSysEx is zero, in bytes including the 0xF0 and 0xF7.
const DefaultMaxSysEx = 1 << 16

// ErrSysExTooLong reports a system exclusive message that exceeded the
// size limit of a [Parser]. The parser drops the message.
var ErrSysExTooLong = errors.New("midi: system exclusive message exceeds the size limit")

// Input is one item produced by a [Parser]: a message, a complete system
// exclusive message, or an error.
type Input struct {
	// Message is the fixed-length message, valid when SysEx and Err are
	// empty.
	Message Message
	// SysEx is a complete system exclusive message, 0xF0 to 0xF7. The
	// caller owns the slice.
	SysEx []byte
	// Err is [ErrSysExTooLong] when the parser dropped an oversized system
	// exclusive message.
	Err error
}

// Parser turns a stream of MIDI 1.0 bytes, such as raw input from a MIDI
// port, into messages. The zero value is ready to use.
//
// The parser follows the MIDI 1.0 rules for a receiver: a data byte without
// a status byte repeats the last channel status (running status), system
// realtime bytes may appear anywhere, even inside another message, and do not
// disturb it, any other status byte abandons an unfinished message, and
// system common and system exclusive bytes cancel running status. Undefined
// status bytes, stray data bytes, a stray 0xF7 and system exclusive messages
// that another status byte cuts short are dropped without a result.
type Parser struct {
	// MaxSysEx limits the size of a system exclusive message in bytes,
	// including 0xF0 and 0xF7. Zero or less means [DefaultMaxSysEx]. A longer
	// message is dropped and reported once with [ErrSysExTooLong].
	MaxSysEx int

	status  Status // channel status for running status, or a system common status being read.
	data    [2]uint8
	n       int  // data bytes received for status.
	inSysEx bool // between 0xF0 and 0xF7.
	skip    bool // dropping an oversized system exclusive message.
	sysex   []byte
}

// Reset discards partial input and running status, for example after a
// port was reopened. MaxSysEx is kept.
func (p *Parser) Reset() {
	p.status, p.n = 0, 0
	p.inSysEx, p.skip = false, false
	p.sysex = nil
}

// Feed processes one byte. When it completes an item it returns it with true.
// One byte completes at most one item.
func (p *Parser) Feed(b byte) (Input, bool) {
	st := Status(b)
	if st >= RealtimeClock {
		if m := (Message{Status: st}); m.Valid() {
			return Input{Message: m}, true
		}
		return Input{}, false
	}
	if b < 0x80 {
		return p.feedData(b)
	}
	// A non-realtime status byte ends any system exclusive message.
	if p.inSysEx {
		in, ok := p.endSysEx(st == EndOfExclusive)
		if st == EndOfExclusive {
			return in, ok
		}
	}
	p.n = 0
	switch {
	case st < 0xF0:
		p.status = st
	case st == SysExStart:
		p.status = 0
		p.inSysEx, p.skip = true, false
		p.sysex = append(p.sysex[:0], byte(SysExStart))
	case st == TuneRequest:
		p.status = 0
		return Input{Message: Message{Status: st}}, true
	case st == MTCQuarterFrame || st == SongPosition || st == SongSelect:
		p.status = st
	default: // Undefined system common status or a stray 0xF7.
		p.status = 0
	}
	return Input{}, false
}

func (p *Parser) feedData(b byte) (Input, bool) {
	if p.inSysEx {
		if p.skip {
			return Input{}, false
		}
		limit := p.MaxSysEx
		if limit <= 0 {
			limit = DefaultMaxSysEx
		}
		if len(p.sysex)+2 > limit { // Keep room for the closing 0xF7.
			p.skip, p.sysex = true, nil
			return Input{Err: ErrSysExTooLong}, true
		}
		p.sysex = append(p.sysex, b)
		return Input{}, false
	}
	if p.status == 0 {
		return Input{}, false
	}
	p.data[p.n] = b
	p.n++
	if p.n < DataLen(p.status) {
		return Input{}, false
	}
	m := Message{Status: p.status, Data1: p.data[0]}
	if p.n == 2 {
		m.Data2 = p.data[1]
	}
	p.n = 0
	if p.status >= 0xF0 {
		p.status = 0 // System common messages end running status.
	}
	return Input{Message: m}, true
}

// endSysEx leaves system exclusive state. A closed message is returned
// unless it was dropped; a cut short one is dropped.
func (p *Parser) endSysEx(closed bool) (Input, bool) {
	skip := p.skip
	data := p.sysex
	p.inSysEx, p.skip, p.sysex = false, false, nil
	if !closed || skip {
		return Input{}, false
	}
	return Input{SysEx: append(data, byte(EndOfExclusive))}, true
}

// Parse feeds every byte of data to the parser and calls yield for each
// item completed. It stops when yield returns false.
func (p *Parser) Parse(data []byte, yield func(Input) bool) {
	for _, b := range data {
		if in, ok := p.Feed(b); ok && !yield(in) {
			return
		}
	}
}
