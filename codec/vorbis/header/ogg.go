// Package header reads Vorbis identification and metadata packets.
package header

import (
	"bytes"
	"encoding/binary"
	"errors"

	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Identifier is the canonical name for Vorbis audio.
const Identifier = "Vorbis"

// InspectOgg reads the rate from a Vorbis identification packet.
func InspectOgg(packet []byte) int {
	if len(packet) != 30 || string(packet[:7]) != "\x01vorbis" ||
		binary.LittleEndian.Uint32(packet[7:11]) != 0 || packet[11] == 0 || packet[29]&1 == 0 {
		return 0
	}
	shortBlock := packet[28] & 15
	longBlock := packet[28] >> 4
	if shortBlock < 6 || longBlock > 13 || shortBlock > longBlock {
		return 0
	}
	rate := binary.LittleEndian.Uint32(packet[12:16])
	if rate > 1_048_575 {
		return 0
	}
	return int(rate)
}

// ReadOggHeaders reads up to three consecutive Vorbis headers.
func ReadOggHeaders(packets *ogg.Reader, count int) ([3][]byte, error) {
	var headers [3][]byte
	if count < 0 || count > len(headers) {
		return headers, errors.New("invalid Vorbis header count")
	}
	for i := range count {
		packet, err := packets.NextHeader()
		if err != nil {
			return headers, err
		}
		headers[i] = bytes.Clone(packet)
	}
	return headers, nil
}

// ReadOggTags reads metadata headers of a selected Vorbis stream.
func ReadOggTags(packets *ogg.Reader) (tagdata.Result, error) {
	headers, err := ReadOggHeaders(packets, 2)
	if err != nil {
		return tagdata.Result{}, err
	}
	return ParseCommentPacket(headers[1])
}

// ParseCommentPacket parses a complete Vorbis comment packet.
func ParseCommentPacket(packet []byte) (tagdata.Result, error) {
	if len(packet) < 8 || string(packet[:7]) != "\x03vorbis" || packet[len(packet)-1]&1 == 0 {
		return tagdata.Result{}, errors.New("invalid Vorbis comment header")
	}
	var tags tagdata.Result
	err := tagdata.ReadVorbisCommentBytes(packet[7:len(packet)-1], &tags)
	return tags, err
}
