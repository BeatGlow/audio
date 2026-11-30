// Package matroska registers Matroska and WebM audio decoding and writes Matroska PCM.
package matroska

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat("Matroska") }
