// Package wma registers ASF files containing Windows Media Audio.
package wma

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/wma"
)

func init() {
	audio.Register(audio.Registration{
		Name: codec.CodecWMA,
		Probe: audio.PrefixProbe(len(wma.ASFHeaderGUID), func(p []byte) bool {
			return string(p) == wma.ASFHeaderGUID
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
