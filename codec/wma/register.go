// Package wma registers ASF files containing Windows Media Audio.
package wma

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/wma/asf"
)

func init() {
	audio.Register(audio.Registration{
		Name: asf.Identifier,
		Probe: audio.PrefixProbe(len(asf.Signature), func(p []byte) bool {
			return string(p) == asf.Signature
		}),
		OpenDecoder: asf.OpenDecoder,
	})
}
