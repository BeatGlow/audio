// Package vorbis encodes Ogg Vorbis and registers Vorbis decoding with audio.
package vorbis

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/ogg"
	oggdecode "github.com/BeatGlow/audio/codec/ogg/decode"
	vorbisstream "github.com/BeatGlow/audio/codec/vorbis/bitstream"
)

func init() {
	audio.Register(audio.Registration{
		Name:        vorbisstream.Identifier,
		Probe:       audio.PrefixProbe(len(ogg.Signature), ogg.MatchPrefix),
		OpenDecoder: oggdecode.OpenDecoder,
	})
}
