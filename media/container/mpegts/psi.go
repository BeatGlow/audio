package mpegts

import (
	"errors"
	"fmt"
)

// Table ids of ITU-T H.222.0 Table 2-31.
const (
	tablePAT = 0x00
	tablePMT = 0x02
)

// maxSection bounds a PAT or PMT section. The section_length field of a
// program map section is at most 1021 (clause 2.4.4.9), and of a program
// association section 1021 as well, so the whole section is 1024 bytes.
const maxSection = 1024

var (
	errSectionShort  = errors.New("section too short")
	errSectionSyntax = errors.New("bad section syntax")
	errSectionCRC    = errors.New("CRC_32 mismatch")
)

// sectionReader reassembles sections from the payloads of the packets of one
// PID, with the pointer_field of clause 2.4.4.1 and 2.4.4.2.
type sectionReader struct {
	buf    []byte
	active bool
}

func (s *sectionReader) reset() { s.buf, s.active = s.buf[:0], false }

// push adds the payload of one transport packet. It calls emit with each
// complete section, which stays valid during the call.
func (s *sectionReader) push(p []byte, start bool, emit func([]byte)) {
	if !start {
		if s.active {
			s.consume(p, emit)
		}
		return
	}
	if len(p) == 0 {
		return
	}
	pointer := int(p[0])
	p = p[1:]
	if pointer > len(p) {
		s.reset()
		return
	}
	if s.active {
		// The bytes before the pointer end the section in progress.
		s.consume(p[:pointer], emit)
		s.reset()
	}
	s.consume(p[pointer:], emit)
}

// consume reads sections from p. A byte 0xFF where a table_id would start
// is stuffing, and the rest of the payload is stuffing too (clause 2.4.4).
func (s *sectionReader) consume(p []byte, emit func([]byte)) {
	for len(p) > 0 {
		if !s.active {
			if p[0] == 0xFF {
				return
			}
			s.active, s.buf = true, s.buf[:0]
		}
		if len(s.buf) < 3 {
			n := min(3-len(s.buf), len(p))
			s.buf, p = append(s.buf, p[:n]...), p[n:]
			if len(s.buf) < 3 {
				return
			}
		}
		total := 3 + (int(s.buf[1]&0x0F)<<8 | int(s.buf[2]))
		if total > maxSection {
			s.reset()
			return
		}
		n := min(total-len(s.buf), len(p))
		s.buf, p = append(s.buf, p[:n]...), p[n:]
		if len(s.buf) == total {
			emit(s.buf)
			s.reset()
		}
	}
}

// section is a long-form section with its CRC verified.
type section struct {
	tableID uint8
	idExt   uint16 // transport_stream_id of a PAT, program_number of a PMT.
	version uint8
	current bool // current_next_indicator.
	number  uint8
	last    uint8
	body    []byte // After the 8-byte header, without the CRC_32.
}

// parseSection checks the syntax of a section of the long form that Table 2-30
// and Table 2-33 of ITU-T H.222.0 define: section_syntax_indicator 1, a
// section_length that fits, and a CRC_32 that the Annex A model accepts.
func parseSection(b []byte) (section, error) {
	if len(b) < 12 {
		return section{}, errSectionShort
	}
	if b[1]&0x80 == 0 {
		return section{}, fmt.Errorf("%w: section_syntax_indicator is 0", errSectionSyntax)
	}
	if length := int(b[1]&0x0F)<<8 | int(b[2]); 3+length != len(b) {
		return section{}, fmt.Errorf("%w: section_length %d for %d bytes", errSectionSyntax, length, len(b))
	}
	if crc32(b) != 0 {
		return section{}, errSectionCRC
	}
	return section{
		tableID: b[0],
		idExt:   uint16(b[3])<<8 | uint16(b[4]),
		version: b[5] >> 1 & 0x1F,
		current: b[5]&1 != 0,
		number:  b[6],
		last:    b[7],
		body:    b[8 : len(b)-4],
	}, nil
}

// program is an entry of the program association section.
type program struct {
	number uint16
	pid    uint16 // network_PID for program 0, else program_map_PID.
}

// parsePAT reads the program loop of a program association section, Table 2-30.
func parsePAT(s section) ([]program, error) {
	if s.tableID != tablePAT {
		return nil, fmt.Errorf("%w: table_id %#x is not a PAT", errSectionSyntax, s.tableID)
	}
	if len(s.body)%4 != 0 {
		return nil, fmt.Errorf("%w: PAT loop of %d bytes", errSectionSyntax, len(s.body))
	}
	var out []program
	for b := s.body; len(b) >= 4; b = b[4:] {
		out = append(out, program{number: uint16(b[0])<<8 | uint16(b[1]), pid: uint16(b[2]&0x1F)<<8 | uint16(b[3])})
	}
	return out, nil
}

// esInfo is an entry of the elementary stream loop of a program map section.
type esInfo struct {
	streamType  uint8
	pid         uint16
	descriptors []byte
}

// parsePMT reads the elementary stream loop of a program map section,
// Table 2-33. It returns the program number and the streams in section order.
func parsePMT(s section) (streams []esInfo, err error) {
	if s.tableID != tablePMT {
		return nil, fmt.Errorf("%w: table_id %#x is not a PMT", errSectionSyntax, s.tableID)
	}
	b := s.body
	if len(b) < 4 {
		return nil, errSectionShort
	}
	// PCR_PID (2 bytes), then program_info_length and its descriptors.
	infoLen := int(b[2]&0x0F)<<8 | int(b[3])
	if 4+infoLen > len(b) {
		return nil, fmt.Errorf("%w: program_info_length %d", errSectionSyntax, infoLen)
	}
	b = b[4+infoLen:]
	for len(b) > 0 {
		if len(b) < 5 {
			return nil, fmt.Errorf("%w: cut-short stream entry", errSectionSyntax)
		}
		n := int(b[3]&0x0F)<<8 | int(b[4])
		if 5+n > len(b) {
			return nil, fmt.Errorf("%w: ES_info_length %d", errSectionSyntax, n)
		}
		streams = append(streams, esInfo{
			streamType:  b[0],
			pid:         uint16(b[1]&0x1F)<<8 | uint16(b[2]),
			descriptors: b[5 : 5+n],
		})
		b = b[5+n:]
	}
	return streams, nil
}

// hasDescriptor reports whether a descriptor loop holds a descriptor with the
// tag. A malformed loop ends the search.
func hasDescriptor(loop []byte, tag byte) bool {
	for len(loop) >= 2 {
		n := int(loop[1])
		if 2+n > len(loop) {
			return false
		}
		if loop[0] == tag {
			return true
		}
		loop = loop[2+n:]
	}
	return false
}
