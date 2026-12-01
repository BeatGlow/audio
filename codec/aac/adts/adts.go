// Package adts reads and writes the fixed and variable ADTS headers.
package adts

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Identifier identifies AAC payloads.
const Identifier = "AAC"

// Format identifies the ADTS transport.
const Format = "ADTS"

// MatchPrefix reports whether the prefix contains an ADTS sync word and header.
func MatchPrefix(prefix []byte) bool {
	return len(prefix) >= HeaderSize && prefix[0] == 0xff && prefix[1]&0xf6 == 0xf0
}

const (
	HeaderSize                    = 7
	CRCSize                       = 2
	MaxFrameLength                = 1<<13 - 1
	VariableBitRateBufferFullness = 1<<11 - 1
)

var (
	ErrShortHeader = errors.New("ADTS header is shorter than 7 bytes")
	ErrSyncWord    = errors.New("invalid ADTS syncword")
)

// Header contains the transport fields used by the AAC reader and writer.
// Profile is the audio object type minus one for MPEG-4 AAC-LC.
type Header struct {
	MPEGID                 uint8
	Profile                uint8
	SamplingFrequencyIndex uint8
	ChannelConfiguration   uint8
	FrameLength            int
	BufferFullness         uint16
	NumRawDataBlocks       uint8
	CRCPresent             bool
}

// PayloadOffset locates the payload of a single-raw-data-block frame.
func (h Header) PayloadOffset() int {
	if h.CRCPresent {
		return HeaderSize + CRCSize
	}
	return HeaderSize
}

// Parse reads the 56-bit ADTS fixed and variable headers specified by
// ISO/IEC 14496-3, Annex 1.A. It leaves optional CRC data to the caller.
func Parse(data []byte) (Header, error) {
	if len(data) < HeaderSize {
		return Header{}, ErrShortHeader
	}
	word := uint64(binary.BigEndian.Uint32(data))<<24 |
		uint64(binary.BigEndian.Uint16(data[4:]))<<8 | uint64(data[6])
	if word>>44 != 0xfff || word>>41&3 != 0 {
		return Header{}, ErrSyncWord
	}
	h := Header{
		MPEGID:                 uint8(word >> 43 & 1),
		Profile:                uint8(word >> 38 & 3),
		SamplingFrequencyIndex: uint8(word >> 34 & 15),
		ChannelConfiguration:   uint8(word >> 30 & 7),
		FrameLength:            int(word >> 13 & MaxFrameLength),
		BufferFullness:         uint16(word >> 2 & VariableBitRateBufferFullness),
		NumRawDataBlocks:       uint8(word & 3),
		CRCPresent:             word>>40&1 == 0,
	}
	if h.SamplingFrequencyIndex > 12 {
		return Header{}, fmt.Errorf("unsupported ADTS sampling_frequency_index %d", h.SamplingFrequencyIndex)
	}
	if h.FrameLength < h.PayloadOffset() {
		return Header{}, fmt.Errorf("ADTS frame length %d is shorter than its header (%d bytes)",
			h.FrameLength, h.PayloadOffset())
	}
	return h, nil
}

// Build writes the fixed and variable headers of a CRC-free ADTS frame.
func Build(h Header) ([]byte, error) {
	if h.MPEGID > 1 || h.Profile > 3 || h.SamplingFrequencyIndex > 12 ||
		h.ChannelConfiguration > 7 || h.NumRawDataBlocks > 3 ||
		h.BufferFullness > VariableBitRateBufferFullness ||
		h.FrameLength < HeaderSize || h.FrameLength > MaxFrameLength {
		return nil, errors.New("invalid ADTS header fields")
	}
	word := uint64(0xfff)<<44 | uint64(h.MPEGID)<<43 | 1<<40 |
		uint64(h.Profile)<<38 | uint64(h.SamplingFrequencyIndex)<<34 |
		uint64(h.ChannelConfiguration)<<30 | uint64(h.FrameLength)<<13 |
		uint64(h.BufferFullness)<<2 | uint64(h.NumRawDataBlocks)
	data := make([]byte, HeaderSize)
	binary.BigEndian.PutUint32(data, uint32(word>>24))
	binary.BigEndian.PutUint16(data[4:], uint16(word>>8))
	data[6] = byte(word)
	return data, nil
}
