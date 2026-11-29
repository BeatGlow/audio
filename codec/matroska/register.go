// Package matroska registers Matroska and WebM audio decoding with audio.
package matroska

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

func init() {
	audio.RegisterFormat("Matroska", "\x1a\x45\xdf\xa3", codec.OpenBackend)
}
