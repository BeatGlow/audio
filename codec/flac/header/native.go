// Package header reads FLAC stream headers and metadata.
package header

import (
	"encoding/binary"
	"errors"
	"io"
)

// Identifier identifies FLAC audio.
const Identifier = "FLAC"

// Signature marks the start of a native FLAC stream.
const Signature = "fLaC"

// ErrUnsupported indicates an unsupported or reserved FLAC bitstream value.
var ErrUnsupported = errors.New("FLAC: unsupported or reserved bitstream value")

type StreamInfo struct {
	SampleRate int
	Channels   int
	BitDepth   int
}

// StreamInfoSize is the size of the STREAMINFO metadata body.
const StreamInfoSize = 34

// MetadataByteLimit bounds the leading metadata in native and Ogg FLAC.
const MetadataByteLimit = 64 << 20

const (
	metadataHeaderSize = 4
	streamHeaderSize   = len(Signature) + metadataHeaderSize + StreamInfoSize
	streamInfoBlock    = 0
	vorbisCommentBlock = 4
	pictureBlock       = 6
)

// StreamHeader contains the STREAMINFO fields used by the probe and decoder.
type StreamHeader struct {
	StreamInfo
	MinBlockSize uint16
	MaxBlockSize uint16
	TotalSamples uint64
	LastMetadata bool
}

type metadataHeader struct {
	size int
	kind byte
	last bool
}

func parseMetadataHeader(data []byte) (metadataHeader, error) {
	if len(data) < metadataHeaderSize {
		return metadataHeader{}, io.ErrUnexpectedEOF
	}
	kind := data[0] & 0x7f
	if kind == 127 {
		return metadataHeader{}, ErrUnsupported
	}
	return metadataHeader{
		size: int(data[1])<<16 | int(data[2])<<8 | int(data[3]),
		kind: kind,
		last: data[0]&0x80 != 0,
	}, nil
}

// ReadStreamHeader reads the FLAC signature and the required STREAMINFO block.
func ReadStreamHeader(r io.Reader) (StreamHeader, error) {
	var data [streamHeaderSize]byte
	if _, err := io.ReadFull(r, data[:]); err != nil {
		return StreamHeader{}, err
	}
	return ParseStreamHeader(data[:])
}

// ParseStreamHeader reads the signature and the required STREAMINFO block in
// a native stream prefix or an Ogg FLAC identification packet.
func ParseStreamHeader(data []byte) (StreamHeader, error) {
	if len(data) < streamHeaderSize {
		return StreamHeader{}, io.ErrUnexpectedEOF
	}
	if string(data[:len(Signature)]) != Signature {
		return StreamHeader{}, errors.New("invalid FLAC signature")
	}
	block, err := parseMetadataHeader(data[len(Signature):])
	if err != nil {
		return StreamHeader{}, err
	}
	if block.kind != streamInfoBlock || block.size != StreamInfoSize {
		return StreamHeader{}, errors.New("invalid first FLAC metadata block")
	}
	info, err := ParseStreamInfo(data[len(Signature)+metadataHeaderSize : streamHeaderSize])
	info.LastMetadata = block.last
	return info, err
}

// ParseStreamInfo reads the standalone STREAMINFO metadata body defined in
// RFC 9639 section 8.2.
func ParseStreamInfo(body []byte) (StreamHeader, error) {
	if len(body) != StreamInfoSize {
		return StreamHeader{}, errors.New("invalid FLAC STREAMINFO size")
	}
	format := binary.BigEndian.Uint64(body[10:18])
	return StreamHeader{
		StreamInfo: StreamInfo{
			SampleRate: int(format >> 44),
			Channels:   1 + int(format>>41&7),
			BitDepth:   1 + int(format>>36&31),
		},
		MinBlockSize: binary.BigEndian.Uint16(body[:2]),
		MaxBlockSize: binary.BigEndian.Uint16(body[2:4]),
		TotalSamples: format & ((1 << 36) - 1),
	}, nil
}
