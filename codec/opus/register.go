// Package opus provides Ogg Opus encoding and registers Opus decoding.
package opus

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/mp4"
	mp4decode "github.com/BeatGlow/audio/codec/mp4/decode"
	"github.com/BeatGlow/audio/codec/ogg"
	oggdecode "github.com/BeatGlow/audio/codec/ogg/decode"
	opusheader "github.com/BeatGlow/audio/codec/opus/header"
)

func init() {
	audio.Register(audio.Registration{
		Name:        opusheader.Identifier,
		Probe:       audio.PrefixProbe(len(ogg.Signature), ogg.MatchPrefix),
		OpenDecoder: oggdecode.OpenDecoder,
	})
	audio.Register(audio.Registration{
		Name:        opusheader.Identifier,
		Probe:       audio.PrefixProbe(12, mp4.MatchPrefix),
		OpenDecoder: mp4decode.OpenDecoder,
	})
}
