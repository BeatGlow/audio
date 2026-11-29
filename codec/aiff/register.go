// Package aiff registers AIFF and AIFC decoding with audio.
package aiff

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

func init() {
	audio.RegisterFormat("AIFF", "FORM????AIFF", codec.OpenBackend)
	audio.RegisterFormat("AIFF", "FORM????AIFC", codec.OpenBackend)
}
