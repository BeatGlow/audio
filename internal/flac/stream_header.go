package flac

import (
	"encoding/binary"
	"errors"
	"io"
)

// StreamInfoSize is the size of the STREAMINFO metadata body.
const StreamInfoSize = 34

// StreamHeader contains the STREAMINFO fields used by the probe and decoder.
type StreamHeader struct {
	StreamInfo
	MinBlockSize uint16
	MaxBlockSize uint16
	TotalSamples uint64
	LastMetadata bool
}

// ReadStreamHeader reads the FLAC marker and mandatory first metadata block.
func ReadStreamHeader(r io.Reader) (StreamHeader, error) {
	var header [8 + StreamInfoSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return StreamHeader{}, err
	}
	if string(header[:4]) != Signature || binary.BigEndian.Uint32(header[4:8])&0x7fffffff != StreamInfoSize {
		return StreamHeader{}, errors.New("invalid FLAC stream header")
	}
	info, err := ParseStreamInfo(header[8:])
	info.LastMetadata = header[4]&0x80 != 0
	return info, err
}

// ParseStreamInfo reads a standalone STREAMINFO metadata body.
func ParseStreamInfo(body []byte) (StreamHeader, error) {
	if len(body) != StreamInfoSize {
		return StreamHeader{}, errors.New("invalid FLAC STREAMINFO size")
	}
	// Sample rate, channel count minus one, bit depth minus one, total samples.
	format := binary.BigEndian.Uint64(body[10:18])
	return StreamHeader{
		StreamInfo: StreamInfo{
			SampleRate: int(format >> 44),
			Channels:   int(format>>41&7) + 1,
			BitDepth:   int(format>>36&31) + 1,
		},
		MinBlockSize: binary.BigEndian.Uint16(body[:2]),
		MaxBlockSize: binary.BigEndian.Uint16(body[2:4]),
		TotalSamples: format & (1<<36 - 1),
	}, nil
}
