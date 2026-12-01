// Package ape registers Monkey's Audio decoding with audio.
package ape

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/tag/id3"
)

// CodecName identifies Monkey's Audio.
const CodecName = codec.CodecAPE

func init() {
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "MAC " || string(p) == "MACF"
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
