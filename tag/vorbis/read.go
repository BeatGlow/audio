package vorbis

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"strings"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

// PictureField is the name of the field that carries an image.
const PictureField = "METADATA_BLOCK_PICTURE"

const (
	vorbisPrefix = "\x03vorbis"
	opusPrefix   = "OpusTags"

	// The largest text of a picture field, a MIME type or a description,
	// that Parse accepts. FLAC allows 64 KiB.
	maxPictureText = 64 << 10
)

// Picture types of the FLAC picture block that map to an artwork role.
const (
	pictureFront = 3
	pictureBack  = 4
)

var errPacket = errors.New("vorbis: invalid comment packet")

// Parse reads a comment payload: the bytes after the packet signature, and
// for Vorbis before the framing bit. A payload damaged after some fields
// returns the fields before the damage with the error.
//
// Artwork reads from memory and stays valid for as long as the metadata.
func Parse(payload []byte) (tag.Metadata, error) {
	var result tagdata.Result
	err := tagdata.ReadVorbisCommentBytes(payload, &result)
	texts := result.Texts[:0]
	for _, field := range result.Texts {
		if strings.EqualFold(field.Name, PictureField) && len(field.Values) == 1 {
			if art, ok := decodePicture(field.Values[0]); ok {
				result.Pictures = append(result.Pictures, art)
				continue
			}
		}
		texts = append(texts, field)
	}
	result.Texts = texts
	return metadata(result), err
}

// ParseVorbis reads a Vorbis comment header packet, including its signature
// and framing bit.
func ParseVorbis(packet []byte) (tag.Metadata, error) {
	if len(packet) < len(vorbisPrefix)+1 || string(packet[:len(vorbisPrefix)]) != vorbisPrefix ||
		packet[len(packet)-1]&1 == 0 {
		return tag.Metadata{}, errPacket
	}
	return Parse(packet[len(vorbisPrefix) : len(packet)-1])
}

// ParseOpus reads an Opus comment header packet, including its signature.
func ParseOpus(packet []byte) (tag.Metadata, error) {
	if len(packet) < len(opusPrefix) || string(packet[:len(opusPrefix)]) != opusPrefix {
		return tag.Metadata{}, errPacket
	}
	return Parse(packet[len(opusPrefix):])
}

// metadata converts the parsed fields and pictures to a snapshot.
func metadata(result tagdata.Result) tag.Metadata { return result.Metadata() }

// decodePicture reads a base64 FLAC picture block. It reports false for a
// value that is not a picture, so the caller keeps it as text.
func decodePicture(value string) (tag.Artwork, bool) {
	block, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return tag.Artwork{}, false
	}
	r := bytes.NewReader(block)
	var kind uint32
	if binary.Read(r, binary.BigEndian, &kind) != nil {
		return tag.Artwork{}, false
	}
	mime, ok := pictureText(r)
	if !ok || !strings.HasPrefix(mime, "image/") {
		return tag.Artwork{}, false
	}
	description, ok := pictureText(r)
	if !ok {
		return tag.Artwork{}, false
	}
	var rest [20]byte // Width, height, depth, palette size and image length.
	if _, err := io.ReadFull(r, rest[:]); err != nil {
		return tag.Artwork{}, false
	}
	size := int64(binary.BigEndian.Uint32(rest[16:]))
	if size == 0 || size != int64(r.Len()) {
		return tag.Artwork{}, false
	}
	role := tag.ArtworkOther
	switch kind {
	case pictureFront:
		role = tag.ArtworkFront
	case pictureBack:
		role = tag.ArtworkBack
	}
	return tagdata.NewArtwork(bytes.NewReader(block), int64(len(block))-size, size, mime, role, description), true
}

func pictureText(r *bytes.Reader) (string, bool) {
	var length uint32
	if binary.Read(r, binary.BigEndian, &length) != nil || length > maxPictureText || int64(length) > int64(r.Len()) {
		return "", false
	}
	text := make([]byte, length)
	_, _ = io.ReadFull(r, text)
	return string(text), true
}
