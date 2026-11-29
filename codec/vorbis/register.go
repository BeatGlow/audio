// Package vorbis registers Ogg Vorbis audio decoding with audio.
package vorbis

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecVorbis) }
