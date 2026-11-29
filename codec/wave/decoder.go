// Package wave registers WAVE decoding with audio.
package wave

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat("WAVE") }
