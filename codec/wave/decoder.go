// Package wave registers WAVE decoding with audio.
package wave

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// FormatName identifies the WAVE container.
const FormatName = "WAVE"

func init() {
	audio.Register(audio.Registration{
		Name:        FormatName,
		Probe:       audio.PrefixProbe(12, iffchunks.Sniff),
		OpenDecoder: openDecoder,
	})
}

func openDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return tagdata.OpenPCM(ctx, input, cfg, FormatName, iffchunks.Open, iffchunks.OpenWithTags, iffchunks.ReadTags)
}
