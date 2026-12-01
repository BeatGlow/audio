// Package wave registers WAVE decoding with audio.
package wave

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/codec/wave/header"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

func init() {
	audio.Register(audio.Registration{
		Name:        header.Format,
		Probe:       audio.PrefixProbe(12, header.Sniff),
		OpenDecoder: openDecoder,
	})
}

func openDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return pcm.OpenPCM(ctx, input, cfg, header.Format, iffchunks.Open, iffchunks.OpenWithTags, header.ReadTags)
}
