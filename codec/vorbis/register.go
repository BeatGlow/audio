// Package vorbis encodes Ogg Vorbis and registers Vorbis decoding with audio.
package vorbis

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/ogg"
	oggdecode "github.com/BeatGlow/audio/codec/ogg/decode"
	vorbisheader "github.com/BeatGlow/audio/codec/vorbis/header"
)

func init() {
	audio.Register(audio.Registration{
		Name:        vorbisheader.Identifier,
		Probe:       audio.PrefixProbe(len(ogg.Signature), ogg.MatchPrefix),
		OpenDecoder: oggdecode.OpenDecoder,
	})
}
