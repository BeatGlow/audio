// Package wave registers WAVE decoding with audio.
package wave

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

func init() {
	audio.Register(audio.Registration{Name: "WAVE", Probe: audio.PrefixProbe(12, iffchunks.Sniff), OpenDecoder: codec.OpenBackend})
}
