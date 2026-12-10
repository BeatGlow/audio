// Package mpeg4audio parses ADTS headers and AudioSpecificConfig.
package mpeg4audio

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/BeatGlow/audio/media"
)

const (
	ADTSHeaderSize                    = 7
	ADTSCRCSize                       = 2
	ADTSMaxFrameLength                = 1<<13 - 1
	ADTSVariableBitRateBufferFullness = 1<<11 - 1
)

var (
	ErrADTSShortHeader = media.Corruptf("ADTS header is shorter than 7 bytes")
	ErrADTSSyncWord    = media.Corruptf("invalid ADTS syncword")
)

// ADTSHeader contains the transport fields used by the AAC reader and writer.
// Profile is the audio object type minus one for MPEG-4 AAC-LC.
type ADTSHeader struct {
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
func (h ADTSHeader) PayloadOffset() int {
	if h.CRCPresent {
		return ADTSHeaderSize + ADTSCRCSize
	}
	return ADTSHeaderSize
}

// ParseADTS reads the 56-bit ADTS fixed and variable headers specified by
// ISO/IEC 14496-3, Annex 1.A. It leaves optional CRC data to the caller.
func ParseADTS(data []byte) (ADTSHeader, error) {
	if len(data) < ADTSHeaderSize {
		return ADTSHeader{}, ErrADTSShortHeader
	}
	word := uint64(binary.BigEndian.Uint32(data))<<24 |
		uint64(binary.BigEndian.Uint16(data[4:]))<<8 | uint64(data[6])
	if word>>44 != 0xfff || word>>41&3 != 0 {
		return ADTSHeader{}, ErrADTSSyncWord
	}
	h := ADTSHeader{
		MPEGID:                 uint8(word >> 43 & 1),
		Profile:                uint8(word >> 38 & 3),
		SamplingFrequencyIndex: uint8(word >> 34 & 15),
		ChannelConfiguration:   uint8(word >> 30 & 7),
		FrameLength:            int(word >> 13 & ADTSMaxFrameLength),
		BufferFullness:         uint16(word >> 2 & ADTSVariableBitRateBufferFullness),
		NumRawDataBlocks:       uint8(word & 3),
		CRCPresent:             word>>40&1 == 0,
	}
	if h.SamplingFrequencyIndex > 12 {
		return ADTSHeader{}, fmt.Errorf("unsupported ADTS sampling_frequency_index %d", h.SamplingFrequencyIndex)
	}
	if h.FrameLength < h.PayloadOffset() {
		return ADTSHeader{}, fmt.Errorf("ADTS frame length %d is shorter than its header (%d bytes)",
			h.FrameLength, h.PayloadOffset())
	}
	return h, nil
}

// BuildADTS writes the fixed and variable headers of a CRC-free ADTS frame.
func BuildADTS(h ADTSHeader) ([]byte, error) {
	if h.MPEGID > 1 || h.Profile > 3 || h.SamplingFrequencyIndex > 12 ||
		h.ChannelConfiguration > 7 || h.NumRawDataBlocks > 3 ||
		h.BufferFullness > ADTSVariableBitRateBufferFullness ||
		h.FrameLength < ADTSHeaderSize || h.FrameLength > ADTSMaxFrameLength {
		return nil, errors.New("invalid ADTS header fields")
	}
	word := uint64(0xfff)<<44 | uint64(h.MPEGID)<<43 | 1<<40 |
		uint64(h.Profile)<<38 | uint64(h.SamplingFrequencyIndex)<<34 |
		uint64(h.ChannelConfiguration)<<30 | uint64(h.FrameLength)<<13 |
		uint64(h.BufferFullness)<<2 | uint64(h.NumRawDataBlocks)
	data := make([]byte, ADTSHeaderSize)
	binary.BigEndian.PutUint32(data, uint32(word>>24))
	binary.BigEndian.PutUint16(data[4:], uint16(word>>8))
	data[6] = byte(word)
	return data, nil
}
