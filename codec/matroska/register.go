// Package matroska registers Matroska and WebM audio decoding and writes Matroska PCM.
package matroska

import (
	"github.com/BeatGlow/audio"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
)

func init() {
	audio.Register(audio.Registration{
		Name: matroskastream.Format,
		Probe: audio.PrefixProbe(len(matroskastream.Signature), func(p []byte) bool {
			return string(p) == matroskastream.Signature
		}),
		OpenDecoder: matroskastream.OpenDecoder,
	})
}
