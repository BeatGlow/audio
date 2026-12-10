package midi

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

// maxVLQ is the largest value of a variable-length quantity of 4 bytes.
const maxVLQ = 0x0FFFFFFF

// WriteOptions control how [WriteFile] encodes a file. The zero value writes
// every status byte.
type WriteOptions struct {
	// RunningStatus leaves out the status byte of a channel message that
	// repeats the status of the previous event. Meta and system exclusive
	// events end running status, as the Standard MIDI Files specification
	// requires.
	RunningStatus bool
}

// WriteFile writes f as a Standard MIDI File of format 0, 1 or 2.
//
// Events must be in ascending tick order with non-negative ticks. Every
// track ends with an end of track meta event: one that is missing is added at
// the tick of the last event, and one that is not the last event is an error.
// A system exclusive event that starts with 0xF0 is written in the F0 form
// and any other one, including an empty one, in the F7 escape form. The header
// track count is the number of tracks of f; the format does not constrain it,
// so a format 0 file with several tracks is written as it is.
//
// Reading the output with [ReadFile] gives back f, plus the added end of
// track events. Only the data bytes a status defines are written, so an
// unused Data2 of a one-byte message reads back as zero.
//
// A file that breaks these rules returns an error wrapping [ErrFormat], and
// a failed write returns the error of w.
func WriteFile(w io.Writer, f *File, o WriteOptions) error {
	if f.Format > 2 {
		return fmt.Errorf("%w: unknown format %d", ErrFormat, f.Format)
	}
	if len(f.Tracks) > math.MaxUint16 {
		return fmt.Errorf("%w: %d tracks exceed the 65535 a file holds", ErrFormat, len(f.Tracks))
	}
	div, err := f.Division.word()
	if err != nil {
		return err
	}
	out := make([]byte, 14)
	copy(out, "MThd")
	binary.BigEndian.PutUint32(out[4:], 6)
	binary.BigEndian.PutUint16(out[8:], uint16(f.Format))
	binary.BigEndian.PutUint16(out[10:], uint16(len(f.Tracks)))
	binary.BigEndian.PutUint16(out[12:], div)
	if _, err := w.Write(out); err != nil {
		return err
	}
	for i := range f.Tracks {
		body, err := o.encodeTrack(&f.Tracks[i], out[:0])
		if err != nil {
			return fmt.Errorf("%w: track %d: %w", ErrFormat, i, err)
		}
		if uint64(len(body)) > math.MaxUint32 {
			return fmt.Errorf("%w: track %d is %d bytes, too long for a chunk", ErrFormat, i, len(body))
		}
		var hdr [8]byte
		copy(hdr[:], "MTrk")
		binary.BigEndian.PutUint32(hdr[4:], uint32(len(body)))
		if _, err := w.Write(hdr[:]); err != nil {
			return err
		}
		if _, err := w.Write(body); err != nil {
			return err
		}
		out = body[:0]
	}
	return nil
}

// word returns the header division field.
func (d Division) word() (uint16, error) {
	if !d.IsSMPTE() {
		if d.TicksPerFrame != 0 {
			return 0, fmt.Errorf("%w: division has ticks per frame but no SMPTE rate", ErrFormat)
		}
		if d.TicksPerQuarter == 0 {
			return 0, fmt.Errorf("%w: division has zero ticks per quarter note", ErrFormat)
		}
		if d.TicksPerQuarter&0x8000 != 0 {
			return 0, fmt.Errorf("%w: %d ticks per quarter note exceed 32767", ErrFormat, d.TicksPerQuarter)
		}
		return d.TicksPerQuarter, nil
	}
	switch {
	case d.TicksPerQuarter != 0:
		return 0, fmt.Errorf("%w: SMPTE division with ticks per quarter note", ErrFormat)
	case d.SMPTEFormat != -24 && d.SMPTEFormat != -25 && d.SMPTEFormat != -29 && d.SMPTEFormat != -30:
		return 0, fmt.Errorf("%w: SMPTE frame rate %d is not -24, -25, -29 or -30", ErrFormat, d.SMPTEFormat)
	case d.TicksPerFrame == 0:
		return 0, fmt.Errorf("%w: SMPTE division has zero ticks per frame", ErrFormat)
	}
	return uint16(uint8(d.SMPTEFormat))<<8 | uint16(d.TicksPerFrame), nil
}

func appendVLQ(dst []byte, v uint32) []byte {
	var tmp [4]byte
	n := 1
	tmp[3] = byte(v & 0x7F)
	for v >>= 7; v != 0; v >>= 7 {
		n++
		tmp[4-n] = byte(v&0x7F) | 0x80
	}
	return append(dst, tmp[4-n:]...)
}

func (o WriteOptions) encodeTrack(t *Track, dst []byte) ([]byte, error) {
	var (
		tick int64
		enc  Encoder
	)
	for i := range t.Events {
		e := &t.Events[i]
		if e.Tick < tick {
			return nil, fmt.Errorf("event %d at tick %d is before tick %d", i, e.Tick, tick)
		}
		if e.Tick-tick > maxVLQ {
			return nil, fmt.Errorf("event %d is %d ticks after the previous one, more than %d", i, e.Tick-tick, maxVLQ)
		}
		if e.Meta != nil && e.SysEx != nil {
			return nil, fmt.Errorf("event %d has both a meta and a system exclusive payload", i)
		}
		dst = appendVLQ(dst, uint32(e.Tick-tick))
		tick = e.Tick
		switch {
		case e.Meta != nil:
			if e.Meta.Type == MetaEndOfTrack && i != len(t.Events)-1 {
				return nil, fmt.Errorf("end of track at event %d is not the last event", i)
			}
			if len(e.Meta.Data) > maxVLQ {
				return nil, fmt.Errorf("event %d: meta data of %d bytes is too long", i, len(e.Meta.Data))
			}
			dst = append(dst, 0xFF, byte(e.Meta.Type))
			dst = appendVLQ(dst, uint32(len(e.Meta.Data)))
			dst = append(dst, e.Meta.Data...)
			enc.Reset()
		case e.SysEx != nil:
			data, status := e.SysEx, byte(0xF7)
			if len(data) > 0 && Status(data[0]) == SysExStart {
				data, status = data[1:], byte(SysExStart)
			}
			if len(data) > maxVLQ {
				return nil, fmt.Errorf("event %d: system exclusive data of %d bytes is too long", i, len(data))
			}
			dst = append(dst, status)
			dst = appendVLQ(dst, uint32(len(data)))
			dst = append(dst, data...)
			enc.Reset()
		default:
			m := e.Message
			if !m.IsChannel() || !m.Valid() {
				return nil, fmt.Errorf("event %d: %#02x %#02x %#02x is not a channel message", i, m.Status, m.Data1, m.Data2)
			}
			if o.RunningStatus {
				dst = enc.Append(dst, m)
			} else {
				dst = m.Append(dst)
			}
		}
	}
	if n := len(t.Events); n == 0 || t.Events[n-1].Meta == nil || t.Events[n-1].Meta.Type != MetaEndOfTrack {
		dst = append(dst, 0, 0xFF, byte(MetaEndOfTrack), 0)
	}
	return dst, nil
}
