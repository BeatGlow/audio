// Package dolby registers standalone AC-3 and E-AC-3 with audio.
package dolby

import "github.com/BeatGlow/audio/codec"

func init() {
	codec.RegisterBuiltinFormat(codec.CodecAC3)
	codec.RegisterBuiltinFormat(codec.CodecEAC3)
}
