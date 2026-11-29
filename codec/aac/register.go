// Package aac registers AAC in ADTS and MP4 with audio.
package aac

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecAAC) }
