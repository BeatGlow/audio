// Package vorbis encodes Ogg Vorbis and registers Vorbis decoding with audio.
package vorbis

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

func init() {
	audio.Register(audio.Registration{
		Name: codec.CodecVorbis,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "OggS"
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
