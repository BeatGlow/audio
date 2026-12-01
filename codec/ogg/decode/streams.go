// Package decode selects and decodes audio streams from Ogg containers.
package decode

import (
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	"github.com/BeatGlow/audio/codec/ogg"
	opusstream "github.com/BeatGlow/audio/codec/opus/bitstream"
	vorbisstream "github.com/BeatGlow/audio/codec/vorbis/bitstream"
	"github.com/BeatGlow/audio/internal/tagdata"
)

const maxHeaderBytes = 8 << 20

// Decoder exposes the PCM and metadata capabilities shared by Ogg audio codecs.
type Decoder interface {
	PCMFormat() audio.Format
	Close() error
	MetadataTags() tagdata.Result
	BufferedInput() int
}

// Inspect reads identification packets to find the first supported audio stream.
func Inspect(source io.Reader) (codec string, sampleRateHz int) {
	codec, sampleRateHz, _ = selectAudio(ogg.NewReader(source), nil)
	return codec, sampleRateHz
}

func newPacketReader(source io.Reader) *ogg.Reader {
	return ogg.NewReader(&io.LimitedReader{R: source, N: maxHeaderBytes})
}

// Open selects an enabled audio payload and opens its decoder.
func Open(ctx context.Context, source io.Reader, registered func(string) bool) (Decoder, string, error) {
	packets := newPacketReader(source)
	codecID, _, err := selectAudio(packets, registered)
	if err != nil {
		return nil, ogg.Format, err
	}
	var decoder Decoder
	switch codecID {
	case opusstream.Identifier:
		decoder, err = opusstream.OpenOgg(ctx, packets)
	case flacstream.Identifier:
		decoder, err = flacstream.OpenOgg(ctx, packets)
	case vorbisstream.Identifier:
		decoder, err = vorbisstream.OpenOgg(ctx, packets)
	}
	name := ogg.Format + "/" + codecID
	if err != nil {
		return nil, name, err
	}
	packets.SetSource(source)
	if file, ok := source.(*io.SectionReader); ok {
		switch d := decoder.(type) {
		case *opusstream.OggDecoder:
			decoder = d.WithOggSeeking(file)
		case *flacstream.OggDecoder:
			decoder = d.WithOggSeeking(file)
		}
	}
	return decoder, name, nil
}

// ReadMetadata reads tags from the first supported audio stream.
func ReadMetadata(source io.Reader) (tagdata.Result, string, error) {
	packets := newPacketReader(source)
	codecID, _, err := selectAudio(packets, nil)
	if err != nil {
		return tagdata.Result{}, ogg.Format, err
	}
	var tags tagdata.Result
	switch codecID {
	case opusstream.Identifier:
		tags, err = opusstream.ReadOggTags(packets)
	case flacstream.Identifier:
		tags, err = flacstream.ReadOggTags(packets)
	case vorbisstream.Identifier:
		tags, err = vorbisstream.ReadOggTags(packets)
	}
	return tags, ogg.Format + "/" + codecID, err
}

func selectAudio(packets *ogg.Reader, enabled func(string) bool) (string, int, error) {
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
	if errors.Is(err, ogg.ErrNoMatchingStream) {
		err = audio.ErrUnsupportedFormat
	}
	return selected, rateHz, err
}

func inspectIdentification(packet []byte) (string, int) {
	if rate := opusstream.InspectOgg(packet); rate != 0 {
		return opusstream.Identifier, rate
	}
	if rate := flacstream.InspectOgg(packet); rate != 0 {
		return flacstream.Identifier, rate
	}
	if rate := vorbisstream.InspectOgg(packet); rate != 0 {
		return vorbisstream.Identifier, rate
	}
	return "", 0
}
