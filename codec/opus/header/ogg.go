// Package header reads Opus identification and metadata packets.
package header

import (
	"errors"
	"io"

	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Identifier identifies OPUS audio.
const Identifier = "Opus"

// ReadOggTags reads metadata packets from a selected stream.
func ReadOggTags(packets *ogg.Reader) (tagdata.Result, error) {
	if _, err := packets.NextHeader(); err != nil {
		return tagdata.Result{}, err
	}
	payload, err := ReadCommentPacket(packets)
	if err != nil {
		return tagdata.Result{}, err
	}
	return ParseComments(payload)
}

// ReadCommentPacket reads and validates the Opus comment packet.
func ReadCommentPacket(packets *ogg.Reader) ([]byte, error) {
	packet, err := packets.Next()
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	if len(packet.Data) < 8 || string(packet.Data[:8]) != "OpusTags" || !packet.PageEnd || packet.Granule != 0 || !packets.EndOfPage() {
		return nil, errors.New("invalid OpusTags header")
	}
	return packet.Data[8:], nil
}

// InspectOgg reports the sample rate from a compatible identification packet.
func InspectOgg(packet []byte) int {
	if len(packet) >= 19 && string(packet[:8]) == "OpusHead" && packet[8]&0xf0 == 0 && packet[9] != 0 {
		return 48000
	}
	return 0
}

// ParseComments parses an OpusTags payload after the signature.
func ParseComments(payload []byte) (tagdata.Result, error) {
	var tags tagdata.Result
	err := tagdata.ReadVorbisCommentBytes(payload, &tags)
	return tags, err
}
