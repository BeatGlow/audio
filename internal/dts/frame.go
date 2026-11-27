// Package dts inspects DTS Core and DTS-HD Master Audio access units and
// decodes self-contained, single-band XLL channel sets.
package dts

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/internal/pcmformat"
)

const (
	coreSync          = 0x7ffe8001
	extensionSync     = 0x64582025
	extensionCoreSync = 0x02b09261
	losslessSync      = 0x41a29547
)

var (
	ErrInvalid     = errors.New("invalid DTS frame")
	ErrUnsupported = errors.New("unsupported DTS frame")
)

// Frame describes one encoded access unit. The payloads borrow from the input.
// Fmt describes the nominal PCM format in BeatGlow's conventional speaker
// order. CoreDependent identifies an XLL frame whose samples require Core PCM.
type Frame struct {
	Fmt           pcmformat.Format
	Samples       int
	Core          []byte
	XLL           []byte
	CoreDependent bool
	coreXCh       int
	lossless      losslessPlan
	asset         assetDescriptor
}

// ParsePacket inspects a packet containing exactly one DTS access unit.
func ParsePacket(packet []byte) (Frame, error) {
	frame, size, err := ParseFrame(packet)
	return exactPacket(frame, size, err, len(packet))
}

func exactPacket(frame Frame, size int, err error, length int) (Frame, error) {
	if err != nil {
		return Frame{}, err
	}
	if size != length {
		return Frame{}, fmt.Errorf("%w: extra bytes after access unit", ErrInvalid)
	}
	return frame, nil
}

func parseDecoderPacket(packet []byte) (Frame, error) {
	frame, size, err := parseAccessUnit(packet)
	return exactPacket(frame, size, err, len(packet))
}

// ParseFrame inspects the first access unit in data and returns its byte length.
// When a complete Core frame ends at the end of data, it is classified as Core.
func ParseFrame(data []byte) (Frame, int, error) {
	f, size, err := parseAccessUnit(data)
	if err != nil || len(f.XLL) == 0 {
		return f, size, err
	}
	if f.asset.syncAt != 0 || f.asset.delay != 0 {
		return Frame{}, 0, fmt.Errorf("%w: XLL packet requires decoder buffering", ErrUnsupported)
	}
	xll, err := f.parseXLL(f.XLL, false)
	if err != nil {
		return Frame{}, 0, err
	}
	if err := validateXLLPending(f.XLL[len(xll.XLL):]); err != nil {
		return Frame{}, 0, err
	}
	return xll, size, nil
}

func parseAccessUnit(data []byte) (Frame, int, error) {
	if len(data) < 4 {
		return Frame{}, 0, io.ErrUnexpectedEOF
	}
	var frame Frame
	var size int
	switch binary.BigEndian.Uint32(data) {
	case coreSync:
		core, n, err := parseCore(data)
		if err != nil {
			return Frame{}, 0, err
		}
		frame, size = core, n
		if len(data)-size < 4 || binary.BigEndian.Uint32(data[size:]) != extensionSync {
			return frame, size, nil
		}
	case extensionSync:
	case 0xfe7f0180, 0x1fffe800, 0xff1f00e8:
		return Frame{}, 0, fmt.Errorf("%w: alternate Core word packing", ErrUnsupported)
	default:
		return Frame{}, 0, fmt.Errorf("%w: missing Core or ExSS sync", ErrInvalid)
	}
	extension, n, err := parseExtension(data[size:], frame.Core)
	if err != nil {
		return Frame{}, 0, err
	}
	return extension, size + n, nil
}

type bitReader struct {
	data []byte
	pos  int
	end  int
	err  error
}

func bitsIn(data []byte) bitReader { return bitReader{data: data, end: len(data) * 8} }

func (r *bitReader) skip(n int) {
	if r.err != nil {
		return
	}
	if n < 0 || n > r.end-r.pos {
		r.err = io.ErrUnexpectedEOF
		return
	}
	r.pos += n
}

func (r *bitReader) read(n int) uint32 {
	start := r.pos
	r.skip(n)
	if r.err != nil {
		return 0
	}
	var out uint32
	for start < r.pos {
		remaining := 8 - start%8
		take := min(remaining, r.pos-start)
		value := uint32(r.data[start/8] >> (remaining - take))
		out = out<<take | value&((1<<take)-1)
		start += take
	}
	return out
}

func (r *bitReader) flag() bool { return r.read(1) != 0 }

// Header CRCs in clauses 7 and 8 use the Annex B CCITT polynomial and
// an all-ones initial register. Including the stored CRC yields zero.
func checkCRC(data []byte) bool {
	crc := uint16(0xffff)
	for _, b := range data {
		crc ^= uint16(b) << 8
		for range 8 {
			high := crc & 0x8000
			crc <<= 1
			if high != 0 {
				crc ^= 0x1021
			}
		}
	}
	return crc == 0
}
