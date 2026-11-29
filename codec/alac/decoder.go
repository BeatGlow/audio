// Package alac registers ALAC decoding with audio.
package alac

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecALAC) }
