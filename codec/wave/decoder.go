// Package wave registers WAVE decoding with audio.
package wave

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Format identifies the WAVE container.
const Format = "WAVE"

func init() {
	audio.Register(audio.Registration{
		Name:        Format,
		Probe:       audio.PrefixProbe(12, iffchunks.Sniff),
		OpenDecoder: openDecoder,
	})
}

func openDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return tagdata.OpenPCM(ctx, input, cfg, Format, iffchunks.Open, iffchunks.OpenWithTags, iffchunks.ReadTags)
}
