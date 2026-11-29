// Package aiff registers AIFF and AIFC decoding with audio.
package aiff

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/audiocodec"
)

func init() {
	audio.RegisterFormat("AIFF", "FORM????AIFF", audiocodec.OpenBackend)
	audio.RegisterFormat("AIFF", "FORM????AIFC", audiocodec.OpenBackend)
	audiocodec.RegisterSourceProbe()
}
