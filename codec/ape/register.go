// Package ape registers Monkey's Audio decoding with audio.
package ape

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecAPE) }
