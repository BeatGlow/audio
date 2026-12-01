// Package vorbis encodes Ogg Vorbis and registers Vorbis decoding with audio.
package vorbis

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

// CodecName identifies Vorbis audio.
const CodecName = codec.CodecVorbis

func init() {
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "OggS"
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
