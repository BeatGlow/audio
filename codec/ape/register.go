// Package ape registers Monkey's Audio decoding with audio.
package ape

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/ape/bitstream"
	"github.com/BeatGlow/audio/codec/ape/header"
	"github.com/BeatGlow/audio/codec/pcm"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.Register(audio.Registration{
		Name:        header.Identifier,
		Probe:       audio.PrefixProbe(4, header.MatchPrefix),
		OpenDecoder: openDecoder,
	})
}

func openDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return pcm.OpenSeekablePCM(ctx, input, cfg, header.Identifier, bitstream.Open, header.ReadTags)
}
