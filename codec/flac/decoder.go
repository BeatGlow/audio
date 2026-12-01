// Package flac encodes native FLAC and registers FLAC decoding with audio.
package flac

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/codec/ogg"
	oggdecode "github.com/BeatGlow/audio/codec/ogg/decode"

	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/tagdata"
)

func init() {
	audio.Register(audio.Registration{
		Name: flacstream.Identifier,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == flac.Signature
		}),
		OpenDecoder: openNativeDecoder,
	})
	audio.Register(audio.Registration{
		Name:        flacstream.Identifier,
		Probe:       audio.PrefixProbe(len(ogg.Signature), ogg.MatchPrefix),
		OpenDecoder: oggdecode.OpenDecoder,
	})
}

func openNativeDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return tagdata.OpenPCM(ctx, input, cfg, flacstream.Identifier, flac.Open, flac.OpenWithTags, flac.ReadTags)
}
