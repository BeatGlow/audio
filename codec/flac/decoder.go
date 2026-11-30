// Package flac encodes native FLAC and registers FLAC decoding with audio.
package flac

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecFLAC) }
