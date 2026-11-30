// Package truehd registers standalone Dolby TrueHD with audio.
package truehd

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecTrueHD) }
