// Package dts decodes DTS audio.
//
// It inspects DTS Core and DTS-HD Master Audio access units and decodes XLL channel
// sets that are self-contained and single-band.
package dts

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/bits"
	"github.com/BeatGlow/audio/media"
)

const (
	coreSync          = 0x7ffe8001
	extensionSync     = 0x64582025
	extensionCoreSync = 0x02b09261
	losslessSync      = 0x41a29547
)

var (
	ErrInvalid     = media.Corruptf("invalid DTS frame")
	ErrUnsupported = errors.New("unsupported DTS frame")
)

// Frame describes one encoded access unit. The payloads borrow from the input.
// Fmt describes the nominal PCM format in BeatGlow's conventional speaker
// order. CoreDependent identifies an XLL frame whose samples require Core PCM.
type Frame struct {
	Fmt           audio.Format
	Samples       int
	Core          []byte
	XLL           []byte
	CoreDependent bool
	coreXCh       int
	lossless      losslessPlan
	asset         assetDescriptor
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

// bitReader reads the MSB-first fields of the stream.
type bitReader = bits.Reader

func bitsIn(data []byte) bitReader { return bits.New(data) }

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
