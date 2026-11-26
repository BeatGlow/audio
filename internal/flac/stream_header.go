package flac

import (
	"encoding/binary"
	"errors"
	"io"
)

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
	var header [42]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return StreamHeader{}, err
	}
	if string(header[:4]) != Signature || binary.BigEndian.Uint32(header[4:8])&0x7fffffff != 34 {
		return StreamHeader{}, errors.New("invalid FLAC stream header")
	}
	// Sample rate, channel count minus one, bit depth minus one, total samples.
	format := binary.BigEndian.Uint64(header[18:26])
	return StreamHeader{
		StreamInfo: StreamInfo{
			SampleRate: int(format >> 44),
			Channels:   int(format>>41&7) + 1,
			BitDepth:   int(format>>36&31) + 1,
		},
		MinBlockSize: binary.BigEndian.Uint16(header[8:10]),
		MaxBlockSize: binary.BigEndian.Uint16(header[10:12]),
		TotalSamples: format & (1<<36 - 1),
		LastMetadata: header[4]&0x80 != 0,
	}, nil
}
