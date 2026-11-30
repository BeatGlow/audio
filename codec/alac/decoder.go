// Package alac reads and writes Apple Lossless audio in progressive MP4.
package alac

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecALAC) }
