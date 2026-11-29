// Package aiff registers AIFF and AIFC decoding with audio.
package aiff

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat("AIFF") }
