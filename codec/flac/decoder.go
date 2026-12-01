// Package flac encodes native FLAC and registers FLAC decoding with audio.
package flac

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/tagdata"
)

// CodecName identifies FLAC audio.
const CodecName = flac.CodecName

func init() {
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == flac.Signature
		}),
		OpenDecoder: openNativeDecoder,
	})
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(4, func(p []byte) bool {
			return string(p) == "OggS"
		}),
		OpenDecoder: codec.OpenBackend,
	})
}

func openNativeDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return tagdata.OpenPCM(ctx, input, cfg, CodecName, flac.Open, flac.OpenWithTags, flac.ReadTags)
}
