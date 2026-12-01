// Package opus provides Ogg Opus encoding and registers Opus decoding.
package opus

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/codec/ogg"
	oggdecode "github.com/BeatGlow/audio/codec/ogg/decode"
	opusstream "github.com/BeatGlow/audio/codec/opus/bitstream"
	"github.com/BeatGlow/audio/internal/alac/mp4"
)

func init() {
	audio.Register(audio.Registration{
		Name:        opusstream.Identifier,
		Probe:       audio.PrefixProbe(len(ogg.Signature), ogg.MatchPrefix),
		OpenDecoder: oggdecode.OpenDecoder,
	})
	audio.Register(audio.Registration{
		Name:        opusstream.Identifier,
		Probe:       audio.PrefixProbe(12, mp4.Sniff),
		OpenDecoder: codec.OpenBackend,
	})
}
