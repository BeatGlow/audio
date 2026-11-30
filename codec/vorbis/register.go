// Package vorbis encodes Ogg Vorbis and registers Vorbis decoding with audio.
package vorbis

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecVorbis) }
