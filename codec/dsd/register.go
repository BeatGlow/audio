// Package dsd registers DSD formats with audio.
package dsd

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd/bitstream"
	"github.com/BeatGlow/audio/codec/dsd/header"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.RegisterInputFormat(bitstream.SACDFormat, bitstream.IsSACDImage, bitstream.OpenSACDBackend)
	audio.Register(audio.Registration{
		Name: header.Identifier,
		Probe: audio.PrefixProbe(len(header.DSFSignature), func(p []byte) bool {
			return string(p) == header.DSFSignature
		}),
		OpenDecoder: openContainer(header.Format),
	})
	audio.Register(audio.Registration{
		Name:        header.Identifier,
		Probe:       audio.PrefixProbe(header.DSDIFFPrefixSize, header.MatchDSDIFF),
		OpenDecoder: openContainer(header.DSDIFFFormat),
	})
	audio.Register(audio.Registration{
		Name:        header.Identifier,
		Probe:       audio.PrefixProbe(header.WavPackHeaderSize, header.IsWavPackDSD),
		OpenDecoder: openContainer(header.WavPackFormat),
	})
}

func openContainer(container string) audio.OpenDecoderFunc {
	return func(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
		return bitstream.OpenDecoder(ctx, input, cfg, container)
	}
}
