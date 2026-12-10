// Package all registers every built-in wavetable bank format with
// [synth.LoadBank].
package all

import (
	_ "github.com/BeatGlow/audio/synth/dls"
	_ "github.com/BeatGlow/audio/synth/gus"
	_ "github.com/BeatGlow/audio/synth/sf2"
	_ "github.com/BeatGlow/audio/synth/sfz"
)
