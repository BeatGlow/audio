// Package matroska registers Matroska and WebM audio decoding with audio.
package matroska

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat("Matroska") }
