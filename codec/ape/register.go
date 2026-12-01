// Package ape registers Monkey's Audio decoding with audio.
package ape

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.Register(audio.Registration{
		Name: codec.CodecAPE,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "MAC " || string(p) == "MACF"
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
