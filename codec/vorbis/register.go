// Package vorbis encodes Ogg Vorbis and registers Vorbis decoding with audio.
package vorbis

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/codec/ogg/decode"
	"github.com/BeatGlow/audio/codec/vorbis/header"
)

func init() {
	audio.Register(audio.Registration{
		Name:        header.Identifier,
		Probe:       audio.PrefixProbe(len(ogg.Signature), ogg.MatchPrefix),
		OpenDecoder: decode.OpenDecoder,
	})
}
