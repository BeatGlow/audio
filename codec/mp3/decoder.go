// Package mp3 registers MP3 decoding and provides an MPEG-1 CBR encoder.
package mp3

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/mp3/bitstream"
	"github.com/BeatGlow/audio/codec/mp3/header"
	"github.com/BeatGlow/audio/internal/mp3"
	_ "github.com/BeatGlow/audio/tag/id3"
)

// ErrCorruptStream indicates invalid or incomplete MP3 audio data.
var ErrCorruptStream = mp3.ErrCorruptStream

func init() {
	audio.Register(audio.Registration{
		Name:        header.Identifier,
		Probe:       audio.PrefixProbe(4, header.IsLayerIIIHeader),
		OpenDecoder: bitstream.OpenDecoder,
	})
}
