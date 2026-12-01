// Package alac reads and writes Apple Lossless audio in progressive MP4.
package alac

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/internal/alac/mp4"
)

// CodecName identifies ALAC audio.
const CodecName = alac.CodecName

func init() {
	audio.Register(audio.Registration{
		Name:        CodecName,
		Probe:       audio.PrefixProbe(12, mp4.Sniff),
		OpenDecoder: codec.OpenBackend,
	})
}
