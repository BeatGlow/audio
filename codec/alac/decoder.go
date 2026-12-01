// Package alac reads and writes Apple Lossless audio in progressive MP4.
package alac

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/alac/bitstream"
	"github.com/BeatGlow/audio/codec/mp4"
	mp4decode "github.com/BeatGlow/audio/codec/mp4/decode"
)

func init() {
	audio.Register(audio.Registration{
		Name:        bitstream.Identifier,
		Probe:       audio.PrefixProbe(12, mp4.MatchPrefix),
		OpenDecoder: mp4decode.OpenDecoder,
	})
}
