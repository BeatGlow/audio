// Package opus provides Ogg Opus encoding and registers Opus decoding.
package opus

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/opus"
)

// CodecName identifies Opus audio.
const CodecName = opus.CodecName

func init() {
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "OggS"
		}),
		OpenDecoder: codec.OpenBackend,
	})
	audio.Register(audio.Registration{
		Name:        CodecName,
		Probe:       audio.PrefixProbe(12, mp4.Sniff),
		OpenDecoder: codec.OpenBackend,
	})
}
