// Package dolby registers standalone AC-3 and E-AC-3 with audio.
package dolby

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/dolby"
)

// AC3CodecName and EAC3CodecName identify the Dolby Digital codecs.
const (
	AC3CodecName  = dolby.AC3CodecName
	EAC3CodecName = dolby.EAC3CodecName
)

func init() {
	audio.Register(audio.Registration{
		Name: AC3CodecName,
		Probe: audio.PrefixProbe(6, func(p []byte) bool {
			return len(p) == 6 && p[0] == 0x0b && p[1] == 0x77 && !dolby.IsEnhanced(p)
		}),
		OpenDecoder: codec.OpenBackend,
	})
	audio.Register(audio.Registration{
		Name: EAC3CodecName,
		Probe: audio.PrefixProbe(6, func(p []byte) bool {
			return len(p) == 6 && p[0] == 0x0b && p[1] == 0x77 && dolby.IsEnhanced(p)
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
