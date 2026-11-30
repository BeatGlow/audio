// Package register registers DSD formats with audio.
package register

import "github.com/BeatGlow/audio/codec"

func init() {
	codec.RegisterBuiltinFormat(codec.CodecDSD)
}
