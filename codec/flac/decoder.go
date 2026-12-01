// Package flac encodes native FLAC and registers FLAC decoding with audio.
package flac

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/flac"
)

func init() {
	audio.Register(audio.Registration{Name: codec.CodecFLAC, Probe: audio.PrefixProbe(4, func(p []byte) bool { return string(p) == flac.Signature }), OpenDecoder: codec.OpenBackend})
	audio.Register(audio.Registration{Name: codec.CodecFLAC, Probe: audio.PrefixProbe(4, func(p []byte) bool { return string(p) == "OggS" }), OpenDecoder: codec.OpenBackend})
}
