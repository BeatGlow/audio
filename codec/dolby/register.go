// Package dolby registers standalone AC-3 and E-AC-3 with audio.
package dolby

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/ac3"
	"github.com/BeatGlow/audio/codec/dolby/bitstream"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.Register(audio.Registration{
		Name:        ac3.Identifier,
		Probe:       audio.PrefixProbe(bitstream.PrefixSize, ac3.MatchPrefix),
		OpenDecoder: ac3.OpenDecoder,
	})
	audio.Register(audio.Registration{
		Name:        eac3.Identifier,
		Probe:       audio.PrefixProbe(bitstream.PrefixSize, eac3.MatchPrefix),
		OpenDecoder: eac3.OpenDecoder,
	})
}
