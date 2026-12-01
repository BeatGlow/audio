// Package dsd registers DSD formats with audio.
package dsd

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/dsd"
)

// SACDFormat identifies the SACD image route.
const SACDFormat = "SACD"

// CodecName identifies DSD audio.
const CodecName = dsd.CodecName

func init() {
	audio.RegisterInputFormat(SACDFormat, codec.IsSACDImage, codec.OpenSACDBackend)
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "DSD "
		}),
		OpenDecoder: codec.OpenBackend,
	})
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(16, func(p []byte) bool {
			return len(p) == 16 && string(p[:4]) == "FRM8" && string(p[12:]) == "DSD "
		}),
		OpenDecoder: codec.OpenBackend,
	})
	audio.Register(audio.Registration{
		Name:        CodecName,
		Probe:       audio.PrefixProbe(dsd.WavPackHeaderSize, dsd.IsWavPackDSD),
		OpenDecoder: codec.OpenBackend,
	})
}
