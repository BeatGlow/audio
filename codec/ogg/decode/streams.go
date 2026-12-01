// Package decode selects and decodes audio streams from Ogg containers.
package decode

import (
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	flacBitstream "github.com/BeatGlow/audio/codec/flac/bitstream"
	flacHeader "github.com/BeatGlow/audio/codec/flac/header"
	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/codec/ogg/inspect"
	opusBitstream "github.com/BeatGlow/audio/codec/opus/bitstream"
	opusHeader "github.com/BeatGlow/audio/codec/opus/header"
	vorbisBitstream "github.com/BeatGlow/audio/codec/vorbis/bitstream"
	vorbisHeader "github.com/BeatGlow/audio/codec/vorbis/header"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Decoder exposes the PCM and metadata capabilities shared by Ogg audio codecs.
type Decoder interface {
	PCMFormat() audio.Format
	Close() error
	MetadataTags() tagdata.Result
	BufferedInput() int
}

// Open selects an enabled audio payload and opens its decoder.
func Open(ctx context.Context, source io.Reader, registered func(string) bool) (Decoder, string, error) {
	packets := inspect.NewHeaderReader(source)
	codecID, _, err := inspect.SelectAudio(packets, registered)
	if errors.Is(err, ogg.ErrNoMatchingStream) {
		err = audio.ErrUnsupportedFormat
	}
	if err != nil {
		return nil, ogg.Format, err
	}
	var decoder Decoder
	switch codecID {
	case opusHeader.Identifier:
		decoder, err = opusBitstream.OpenOgg(ctx, packets)
	case flacHeader.Identifier:
		decoder, err = flacBitstream.OpenOgg(ctx, packets)
	case vorbisHeader.Identifier:
		decoder, err = vorbisBitstream.OpenOgg(ctx, packets)
	}
	name := ogg.Format + "/" + codecID
	if err != nil {
		return nil, name, err
	}
	packets.SetSource(source)
	if file, ok := source.(*io.SectionReader); ok {
		switch d := decoder.(type) {
		case *opusBitstream.OggDecoder:
			decoder = d.WithOggSeeking(file)
		case *flacBitstream.OggDecoder:
			decoder = d.WithOggSeeking(file)
		}
	}
	return decoder, name, nil
}
