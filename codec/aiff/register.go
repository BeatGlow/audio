// Package aiff registers AIFF and AIFC decoding with audio.
package aiff

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// Format and AIFCFormat identify the AIFF and AIFF-C containers.
const (
	Format     = "AIFF"
	AIFCFormat = "AIFC"
)

func init() {
	register(Format, false)
	register(AIFCFormat, true)
}

func register(form string, compressed bool) {
	audio.Register(audio.Registration{
		Name: Format,
		Probe: audio.PrefixProbe(12, func(p []byte) bool {
			return len(p) == 12 && string(p[:4]) == "FORM" && string(p[8:]) == form
		}),
		OpenDecoder: func(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
			return tagdata.OpenSeekablePCM(ctx, input, cfg, form, func(ctx context.Context, file *io.SectionReader) (*aiff.Decoder, error) {
				return aiff.Open(ctx, file, compressed)
			}, aiff.ReadTags)
		},
	})
}
