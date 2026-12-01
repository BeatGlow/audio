// Package truehd registers standalone Dolby TrueHD with audio.
package truehd

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/truehd/bitstream"
	"github.com/BeatGlow/audio/codec/truehd/header"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.Register(audio.Registration{
		Name:        header.Identifier,
		Probe:       audio.PrefixProbe(header.StreamPrefixSize, header.MatchPrefix),
		OpenDecoder: bitstream.OpenDecoder,
	})
}
