// Package all registers every built-in format.
//
// It imports [github.com/BeatGlow/audio/media/container/all],
// [github.com/BeatGlow/audio/media/codec/all] and
// [github.com/BeatGlow/audio/media/sequencer/all].
package all

import (
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	_ "github.com/BeatGlow/audio/media/sequencer/all"
)
