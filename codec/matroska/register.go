// Package matroska registers Matroska and WebM audio decoding and writes Matroska PCM.
package matroska

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

func init() {
	audio.Register(audio.Registration{
		Name: "Matroska",
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "\x1a\x45\xdf\xa3"
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
