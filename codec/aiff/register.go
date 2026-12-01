// Package aiff registers AIFF and AIFC decoding with audio.
package aiff

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/tagdata"
)

func init() {
	register("AIFF", false)
	register("AIFC", true)
}

func register(form string, compressed bool) {
	audio.Register(audio.Registration{
		Name: "AIFF",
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
