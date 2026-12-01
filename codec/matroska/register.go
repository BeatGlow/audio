// Package matroska registers Matroska and WebM audio decoding and writes Matroska PCM.
package matroska

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

// FormatName identifies the Matroska container.
const FormatName = "Matroska"

func init() {
	audio.Register(audio.Registration{
		Name: FormatName,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "\x1a\x45\xdf\xa3"
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
