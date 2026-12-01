// Package ape registers Monkey's Audio decoding with audio.
package ape

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/ape/bitstream"
	"github.com/BeatGlow/audio/internal/tagdata"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.Register(audio.Registration{
		Name:        bitstream.Identifier,
		Probe:       audio.PrefixProbe(4, bitstream.MatchPrefix),
		OpenDecoder: openDecoder,
	})
}

func openDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return tagdata.OpenSeekablePCM(ctx, input, cfg, bitstream.Identifier, bitstream.Open, bitstream.ReadTags)
}
