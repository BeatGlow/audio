// Package matroska registers Matroska and WebM audio decoding and writes Matroska PCM.
package matroska

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/matroska/bitstream"
	"github.com/BeatGlow/audio/codec/matroska/ebml"
)

func init() {
	audio.Register(audio.Registration{
		Name:        ebml.Format,
		Probe:       audio.PrefixProbe(len(ebml.Signature), ebml.MatchPrefix),
		OpenDecoder: bitstream.OpenDecoder,
	})
}
