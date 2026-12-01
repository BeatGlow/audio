// Package dolby registers standalone AC-3 and E-AC-3 with audio.
package dolby

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/dolby"
)

func init() {
	audio.Register(audio.Registration{
		Name: codec.CodecAC3,
		Probe: audio.PrefixProbe(6, func(p []byte) bool {
			return len(p) == 6 && p[0] == 0x0b && p[1] == 0x77 && !dolby.IsEnhanced(p)
		}),
		OpenDecoder: codec.OpenBackend,
	})
	audio.Register(audio.Registration{
		Name: codec.CodecEAC3,
		Probe: audio.PrefixProbe(6, func(p []byte) bool {
			return len(p) == 6 && p[0] == 0x0b && p[1] == 0x77 && dolby.IsEnhanced(p)
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
