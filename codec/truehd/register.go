// Package truehd registers standalone Dolby TrueHD with audio.
package truehd

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/truehd"
)

// CodecName identifies TrueHD audio.
const CodecName = truehd.CodecName

func init() {
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(truehd.StreamPrefixSize, func(p []byte) bool {
			_, ok := truehd.StreamOffset(p)
			return ok
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
