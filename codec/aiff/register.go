// Package aiff registers AIFF and AIFC decoding with audio.
package aiff

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

func init() {
	audio.Register(audio.Registration{Name: "AIFF", Probe: audio.PrefixProbe(12, func(p []byte) bool { return len(p) == 12 && string(p[:4]) == "FORM" && string(p[8:]) == "AIFF" }), OpenDecoder: codec.OpenBackend})
	audio.Register(audio.Registration{Name: "AIFF", Probe: audio.PrefixProbe(12, func(p []byte) bool { return len(p) == 12 && string(p[:4]) == "FORM" && string(p[8:]) == "AIFC" }), OpenDecoder: codec.OpenBackend})
}
