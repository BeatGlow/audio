// Package opus provides Ogg Opus encoding and registers Opus decoding.
package opus

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecOpus) }
