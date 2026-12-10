package midi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// RMI is a RIFF MIDI file: a Standard MIDI File in a RIFF RMID form, with
// optional INFO text and an optional embedded DLS collection.
type RMI struct {
	File *File
	// Info holds the LIST INFO strings by chunk ID, such as "INAM" for the
	// name and "ICOP" for the copyright, without trailing NUL bytes.
	Info map[string]string
	// DLS is the embedded "RIFF DLS " form, header included, or nil.
	DLS []byte
}

// IsRMI reports whether header, the first 12 bytes or more of a file,
// starts a RIFF RMID form.
func IsRMI(header []byte) bool {
	return len(header) >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "RMID"
}

// ReadRMI parses a RIFF MIDI file: "RIFF" <size> "RMID" followed by chunks
// (S, RP-029 and the RIFF chunk rules). This package reads RMI files but
// does not write them.
//
// Recognized chunks:
//
//   - "data": a complete Standard MIDI File, parsed with ReadFile. The first
//     data chunk wins (C, maintainers' choice (#192)).
//   - "LIST" of type "INFO": subchunks of NUL-terminated text, stored in Info
//     by four-character ID (INAM, ICOP, IART, ICMT, ISFT, ICRD, ISBJ, IENG,
//     IKEY, IGNR and any other ID). Text is cut at the first NUL and stripped
//     of trailing spaces. Valid UTF-8 is kept as is, anything else is decoded
//     as Latin-1, which covers the CP-1252 text of most Windows files except
//     the 0x80 to 0x9F range. The first occurrence of an ID wins (C,
//     maintainers' choice (#192)).
//   - The embedded DLS bank, stored in DLS as a complete "RIFF DLS " form.
//     Accepted variants are a nested "RIFF" chunk of form "DLS " (the
//     standard layout), a "LIST" chunk of type "DLS ", and a top-level
//     "DLS " chunk. The last two are rewrapped in a RIFF header, unless the
//     "DLS " chunk body already starts with "RIFF". The first bank wins.
//     The variants other than the nested RIFF form, and the first-bank
//     rule, are C, maintainers' choice (#192).
//
// Other chunks are skipped. Chunks are word aligned: an odd-sized chunk is
// followed by a pad byte that is not part of its size.
//
// The reader is lenient (C, maintainers' choice (#192)). The RIFF size
// field is ignored, so files with a wrong size are read to the end of the
// input, and the input may end after the data chunk or in the middle of a
// later chunk header or body, which then ends parsing without error. A data chunk cut short is handed to ReadFile
// as is, which decides whether the remainder is usable. A missing data chunk
// is an error wrapping ErrFormat. A read error other than the end of the
// input is returned.
func ReadRMI(r io.Reader) (*RMI, error) {
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, formatErr("reading RMI header", err)
	}
	if !IsRMI(hdr[:]) {
		return nil, fmt.Errorf("%w: not a RIFF RMID form", ErrFormat)
	}
	rmi := &RMI{}
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			if endOfInput(err) {
				break // End of input, or a partial trailing chunk header.
			}
			return nil, fmt.Errorf("midi: read RMI chunk header: %w", err)
		}
		id := string(ch[:4])
		size := binary.LittleEndian.Uint32(ch[4:])
		body, err := readChunk(r, size)
		if err != nil && !endOfInput(err) {
			return nil, fmt.Errorf("midi: read RMI %q chunk: %w", id, err)
		}
		truncated := err != nil
		switch {
		case id == "data" && rmi.File == nil:
			f, ferr := ReadFile(bytes.NewReader(body))
			if ferr != nil {
				return nil, ferr // Prefixed by ReadFile.
			}
			rmi.File = f
		case truncated:
			// Incomplete non-data chunk: ignore it.
		case id == "LIST" && len(body) >= 4 && string(body[:4]) == "INFO":
			rmi.readInfo(body[4:])
		case id == "LIST" && len(body) >= 4 && string(body[:4]) == "DLS " && rmi.DLS == nil:
			rmi.DLS = riffWrap(body)
		case id == "RIFF" && len(body) >= 4 && string(body[:4]) == "DLS " && rmi.DLS == nil:
			rmi.DLS = riffWrap(body)
		case id == "DLS " && rmi.DLS == nil:
			if len(body) >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "DLS " {
				rmi.DLS = body
			} else {
				rmi.DLS = riffWrap(append([]byte("DLS "), body...))
			}
		}
		if truncated {
			break
		}
		if size&1 == 1 {
			if _, err := io.CopyN(io.Discard, r, 1); err != nil {
				if endOfInput(err) {
					break
				}
				return nil, fmt.Errorf("midi: read RMI pad byte: %w", err)
			}
		}
	}
	if rmi.File == nil {
		return nil, fmt.Errorf("%w: RMID form has no data chunk", ErrFormat)
	}
	return rmi, nil
}

// endOfInput reports whether err means the input ended, as opposed to a
// failed read.
func endOfInput(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// riffWrap returns a RIFF chunk holding form, which starts with the form type.
func riffWrap(form []byte) []byte {
	b := make([]byte, 0, 8+len(form))
	b = append(b, "RIFF"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(form)))
	return append(b, form...)
}

// readInfo stores the subchunks of an INFO list body, after the list type.
func (rmi *RMI) readInfo(b []byte) {
	for len(b) >= 8 {
		id := string(b[:4])
		size := int64(binary.LittleEndian.Uint32(b[4:]))
		b = b[8:]
		if size > int64(len(b)) {
			size = int64(len(b))
		}
		text := b[:size]
		b = b[size:]
		if size&1 == 1 && len(b) > 0 {
			b = b[1:]
		}
		if i := bytes.IndexByte(text, 0); i >= 0 {
			text = text[:i]
		}
		s := infoText(bytes.TrimRight(text, " "))
		if rmi.Info == nil {
			rmi.Info = make(map[string]string)
		}
		if _, ok := rmi.Info[id]; !ok {
			rmi.Info[id] = s
		}
	}
}

// infoText returns b as a string, decoding it as Latin-1 unless it is valid
// UTF-8.
func infoText(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	rs := make([]rune, len(b))
	for i, c := range b {
		rs[i] = rune(c)
	}
	return string(rs)
}
