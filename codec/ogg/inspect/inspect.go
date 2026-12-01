// Package inspect reads Ogg audio headers and metadata without opening a PCM decoder.
package inspect

import (
	"io"

	flacheader "github.com/BeatGlow/audio/codec/flac/header"
	"github.com/BeatGlow/audio/codec/ogg"
	opusheader "github.com/BeatGlow/audio/codec/opus/header"
	vorbisheader "github.com/BeatGlow/audio/codec/vorbis/header"
	"github.com/BeatGlow/audio/internal/tagdata"
)

const maxHeaderBytes = 8 << 20

// Inspect reads identification packets to find the first supported audio stream.
func Inspect(source io.Reader) (codec string, sampleRateHz int) {
	codec, sampleRateHz, _ = SelectAudio(ogg.NewReader(source), nil)
	return codec, sampleRateHz
}

// NewHeaderReader limits the bytes read while selecting a stream and reading its headers.
func NewHeaderReader(source io.Reader) *ogg.Reader {
	return ogg.NewReader(&io.LimitedReader{R: source, N: maxHeaderBytes})
}

// ReadMetadata reads tags from the first supported audio stream.
func ReadMetadata(source io.Reader) (tagdata.Result, string, error) {
	packets := NewHeaderReader(source)
	codecID, _, err := SelectAudio(packets, nil)
	if err != nil {
		return tagdata.Result{}, ogg.Format, err
	}
	var tags tagdata.Result
	switch codecID {
	case opusheader.Identifier:
		tags, err = opusheader.ReadOggTags(packets)
	case flacheader.Identifier:
		tags, err = flacheader.ReadOggTags(packets)
	case vorbisheader.Identifier:
		tags, err = vorbisheader.ReadOggTags(packets)
	}
	return tags, ogg.Format + "/" + codecID, err
}

// SelectAudio selects the first enabled audio stream from its identification packet.
func SelectAudio(packets *ogg.Reader, enabled func(string) bool) (string, int, error) {
	var selected string
	var rateHz int
	err := packets.SelectStream(func(packet []byte) bool {
		name, rate := inspectIdentification(packet)
		if name == "" || enabled != nil && !enabled(name) {
			return false
		}
		selected, rateHz = name, rate
		return true
	})

	return selected, rateHz, err
}

func inspectIdentification(packet []byte) (string, int) {
	if rate := opusheader.InspectOgg(packet); rate != 0 {
		return opusheader.Identifier, rate
	}
	if rate := flacheader.InspectOgg(packet); rate != 0 {
		return flacheader.Identifier, rate
	}
	if rate := vorbisheader.InspectOgg(packet); rate != 0 {
		return vorbisheader.Identifier, rate
	}
	return "", 0
}
