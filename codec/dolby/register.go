// Package dolby registers standalone AC-3 and E-AC-3 with audio.
package dolby

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/ac3"
	"github.com/BeatGlow/audio/codec/dolby/bitstream"
	"github.com/BeatGlow/audio/codec/dolby/eac3"
	"github.com/BeatGlow/audio/codec/dolby/header"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.Register(audio.Registration{
		Name:        ac3.Identifier,
		Probe:       audio.PrefixProbe(header.PrefixSize, ac3.MatchPrefix),
		OpenDecoder: openDecoder(ac3.Identifier, false),
	})
	audio.Register(audio.Registration{
		Name:        eac3.Identifier,
		Probe:       audio.PrefixProbe(header.PrefixSize, eac3.MatchPrefix),
		OpenDecoder: openDecoder(eac3.Identifier, true),
	})
}

func openDecoder(name string, enhanced bool) audio.OpenDecoderFunc {
	return func(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
		return bitstream.OpenDecoder(ctx, input, cfg, name, enhanced)
	}
}
