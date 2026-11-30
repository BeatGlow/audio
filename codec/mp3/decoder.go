// Package mp3 registers MP3 decoding and provides an MPEG-1 CBR encoder.
package mp3

import (
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/mp3"
)

// ErrCorruptStream indicates invalid or incomplete MP3 audio data.
var ErrCorruptStream = mp3.ErrCorruptStream

func init() { codec.RegisterBuiltinFormat(codec.CodecMP3) }
