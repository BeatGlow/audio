package midi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// ReadFile parses a Standard MIDI File.
//
// Chunks of unknown type are skipped. A file with fewer MTrk chunks than the
// header announces is accepted, and data after the announced number of tracks
// is ignored. Malformed input returns an error wrapping [ErrFormat]. A read
// error other than the end of the input is returned wrapped, and does not
// match ErrFormat.
//
// A file that ends inside a track chunk is accepted (C, maintainers' choice
// (#192)): the events that parsed completely are kept and a truncated event
// at the end is dropped, so a missing end of track event is no error. This
// applies to the last chunk present, which is the last one the header
// announces for a complete file. Errors in earlier chunks, and any other
// malformation, stay errors.
//
// A data byte after a meta or SysEx event reuses the last channel status of
// the track (C, maintainers' choice (#192)). SMF 1.0 says system exclusive
// and meta events cancel running status, so such a file does not conform;
// the mido, py_midicsv and midi-file readers accept it the same way, and
// tml.h stops reading the track there.
func ReadFile(r io.Reader) (*File, error) {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, formatErr("reading header chunk", err)
	}
	if string(hdr[:4]) != "MThd" {
		return nil, fmt.Errorf("%w: missing MThd chunk", ErrFormat)
	}
	n := binary.BigEndian.Uint32(hdr[4:])
	if n < 6 {
		return nil, fmt.Errorf("%w: header chunk length %d is below 6", ErrFormat, n)
	}
	data, err := readChunk(r, n)
	if err != nil {
		return nil, formatErr("reading header chunk", err)
	}
	f := &File{Format: FileFormat(binary.BigEndian.Uint16(data))}
	if f.Format > FormatSequential {
		return nil, fmt.Errorf("%w: unknown format %d", ErrFormat, f.Format)
	}
	ntrks := int(binary.BigEndian.Uint16(data[2:]))
	div := binary.BigEndian.Uint16(data[4:])
	if div&0x8000 != 0 {
		f.Division = Division{SMPTEFormat: int8(div >> 8), TicksPerFrame: uint8(div)}
	} else {
		f.Division = Division{TicksPerQuarter: div}
	}
	for len(f.Tracks) < ntrks {
		got, err := io.ReadFull(r, hdr[:])
		if err != nil {
			if got == 0 && err == io.EOF || len(f.Tracks) > 0 && errors.Is(err, io.ErrUnexpectedEOF) {
				break // Fewer tracks than announced, or trailing garbage.
			}
			return nil, formatErr("reading chunk header", err)
		}
		n := binary.BigEndian.Uint32(hdr[4:])
		if string(hdr[:4]) != "MTrk" {
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return nil, formatErr("skipping chunk", err)
			}
			continue
		}
		body, err := readChunk(r, n)
		short := errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !short {
			return nil, formatErr("reading track chunk", err)
		}
		t, err := parseTrack(body)
		if err != nil && (!short || !errors.Is(err, errTruncated)) {
			return nil, fmt.Errorf("%w: track %d: %w", ErrFormat, len(f.Tracks), err)
		}
		f.Tracks = append(f.Tracks, t)
	}
	return f, nil
}

// formatErr reports a failed read. Input that ends early is malformed and
// wraps ErrFormat and io.ErrUnexpectedEOF; any other read error is an I/O
// error and does not match ErrFormat.
func formatErr(what string, err error) error {
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("midi: %s: %w", what, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrFormat, what, io.ErrUnexpectedEOF)
}

// readChunk reads n bytes, growing the buffer only as data arrives so that a
// bogus length cannot force a large allocation. When the input ends early it
// returns the bytes read together with io.ErrUnexpectedEOF.
func readChunk(r io.Reader, n uint32) ([]byte, error) {
	// Allocate up front for plausible lengths: real chunks are small, and
	// io.ReadAll would regrow and copy a large chunk several times.
	const upfront = 1 << 16
	data := make([]byte, 0, min(n, upfront))
	lr := io.LimitedReader{R: r, N: int64(n)}
	for {
		if len(data) == cap(data) {
			data = append(data, 0)[:len(data)]
		}
		m, err := lr.Read(data[len(data):cap(data)])
		data = data[:len(data)+m]
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(data) != int(n) {
		return data, io.ErrUnexpectedEOF
	}
	return data, nil
}

var errTruncated = errors.New("truncated event")

// vlq decodes a variable-length quantity of at most 4 bytes.
func vlq(b []byte) (v uint32, n int, err error) {
	for n < 4 {
		if n >= len(b) {
			return 0, 0, errTruncated
		}
		c := b[n]
		n++
		v = v<<7 | uint32(c&0x7F)
		if c&0x80 == 0 {
			return v, n, nil
		}
	}
	return 0, 0, errors.New("variable-length quantity longer than 4 bytes")
}

func parseTrack(b []byte) (Track, error) {
	var (
		t       Track
		tick    int64
		running Status // last channel status, kept across meta and SysEx events (C).
	)
	t.Events = make([]Event, 0, len(b)/4+1) // Most events take 3 or 4 bytes.
	for len(b) > 0 {
		delta, n, err := vlq(b)
		if err != nil {
			return t, err
		}
		b = b[n:]
		tick += int64(delta)
		if len(b) == 0 {
			return t, errTruncated
		}
		ev := Event{Tick: tick}
		status := Status(b[0])
		switch {
		case status < 0x80:
			if running == 0 {
				return t, errors.New("data byte without running status")
			}
			status = running
		case status < 0xF0:
			running = status
			b = b[1:]
		default:
			b = b[1:]
		}
		switch {
		case status < 0xF0:
			nd := DataLen(status)
			if len(b) < nd {
				return t, errTruncated
			}
			ev.Message.Status = status
			ev.Message.Data1 = b[0]
			if nd == 2 {
				ev.Message.Data2 = b[1]
			}
			if !ev.Message.Valid() {
				return t, errors.New("data byte above 0x7F")
			}
			b = b[nd:]
		case status == 0xF0 || status == 0xF7:
			l, n, err := vlq(b)
			if err != nil {
				return t, err
			}
			b = b[n:]
			if uint64(l) > uint64(len(b)) {
				return t, errTruncated
			}
			if status == 0xF0 {
				ev.SysEx = make([]byte, 1+l)
				ev.SysEx[0] = 0xF0
				copy(ev.SysEx[1:], b[:l])
			} else {
				// A copy, as for F0, so that the event does not keep the
				// track body alive. Clone keeps an empty escape non-nil.
				ev.SysEx = bytes.Clone(b[:l])
			}
			b = b[l:]
		case status == 0xFF:
			if len(b) == 0 {
				return t, errTruncated
			}
			typ := MetaType(b[0])
			l, n, err := vlq(b[1:])
			if err != nil {
				return t, err
			}
			b = b[1+n:]
			if uint64(l) > uint64(len(b)) {
				return t, errTruncated
			}
			ev.Meta = &Meta{Type: typ, Data: b[:l:l]}
			b = b[l:]
			if typ == MetaEndOfTrack {
				t.Events = append(t.Events, ev)
				return t, nil
			}
		default:
			return t, fmt.Errorf("unsupported status byte 0x%02X", status)
		}
		t.Events = append(t.Events, ev)
	}
	return t, nil
}
