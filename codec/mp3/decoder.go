// Package mp3 registers MP3 decoding with audio.
package mp3

import "github.com/BeatGlow/audio/codec"

func init() { codec.RegisterBuiltinFormat(codec.CodecMP3) }
