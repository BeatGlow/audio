// Package flac encodes native FLAC and registers FLAC decoding with audio.
package flac

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/flac/header"
	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/codec/ogg/decode"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/flac"
)

func init() {
	audio.Register(audio.Registration{
		Name: header.Identifier,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == header.Signature
		}),
		OpenDecoder: openNativeDecoder,
	})
	audio.Register(audio.Registration{
		Name:        header.Identifier,
		Probe:       audio.PrefixProbe(len(ogg.Signature), ogg.MatchPrefix),
		OpenDecoder: decode.OpenDecoder,
	})
}

func openNativeDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return pcm.OpenPCM(ctx, input, cfg, header.Identifier, flac.Open, flac.OpenWithTags, header.ReadTags)
}
