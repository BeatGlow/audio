// Package aiff registers AIFF and AIFC decoding with audio.
package aiff

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aiff/header"
	"github.com/BeatGlow/audio/codec/iff"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/aiff"
)

func init() {
	register(header.Format, false)
	register(header.AIFCFormat, true)
}

func register(form string, compressed bool) {
	audio.Register(audio.Registration{
		Name: header.Format,
		Probe: audio.PrefixProbe(iff.FileHeaderSize, func(p []byte) bool {
			return header.MatchPrefix(p, form)
		}),
		OpenDecoder: func(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
			return pcm.OpenSeekablePCM(ctx, input, cfg, form, func(ctx context.Context, file *io.SectionReader) (*aiff.Decoder, error) {
				return aiff.Open(ctx, file, compressed)
			}, header.ReadTags)
		},
	})
}
