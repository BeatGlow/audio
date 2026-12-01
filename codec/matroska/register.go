// Package matroska registers Matroska and WebM audio decoding and writes Matroska PCM.
package matroska

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/matroska/bitstream"
)

func init() {
	audio.Register(audio.Registration{
		Name: bitstream.Format,
		Probe: audio.PrefixProbe(len(bitstream.Signature), func(p []byte) bool {
			return string(p) == bitstream.Signature
		}),
		OpenDecoder: bitstream.OpenDecoder,
	})
}
