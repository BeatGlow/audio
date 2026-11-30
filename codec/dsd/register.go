// Package dsd registers DSD formats with audio.
package dsd

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecDSD) }
