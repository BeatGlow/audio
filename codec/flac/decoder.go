// Package flac registers FLAC decoding with audio.
package flac

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecFLAC) }
