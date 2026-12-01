// Package truehd registers standalone Dolby TrueHD with audio.
package truehd

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/truehd/bitstream"
	"github.com/BeatGlow/audio/internal/truehd"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.Register(audio.Registration{
		Name:        bitstream.Identifier,
		Probe:       audio.PrefixProbe(truehd.StreamPrefixSize, truehd.MatchPrefix),
		OpenDecoder: bitstream.OpenDecoder,
	})
}
