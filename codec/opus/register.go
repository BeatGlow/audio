// Package opus registers Ogg and MP4 Opus audio decoding with audio.
package opus

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecOpus) }
