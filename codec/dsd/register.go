// Package dsd registers DSD formats with audio.
package dsd

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd/bitstream"
	"github.com/BeatGlow/audio/internal/dsd"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.RegisterInputFormat(bitstream.SACDFormat, bitstream.IsSACDImage, bitstream.OpenSACDBackend)
	audio.Register(audio.Registration{
		Name: bitstream.Identifier,
		Probe: audio.PrefixProbe(len(bitstream.DSFSignature), func(p []byte) bool {
			return string(p) == bitstream.DSFSignature
		}),
		OpenDecoder: openContainer(bitstream.Format),
	})
	audio.Register(audio.Registration{
		Name:        bitstream.Identifier,
		Probe:       audio.PrefixProbe(bitstream.DSDIFFPrefixSize, bitstream.MatchDSDIFF),
		OpenDecoder: openContainer(bitstream.DSDIFFFormat),
	})
	audio.Register(audio.Registration{
		Name:        bitstream.Identifier,
		Probe:       audio.PrefixProbe(dsd.WavPackHeaderSize, dsd.IsWavPackDSD),
		OpenDecoder: openContainer(bitstream.WavPackFormat),
	})
}

func openContainer(container string) audio.OpenDecoderFunc {
	return func(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
		return bitstream.OpenDecoder(ctx, input, cfg, container)
	}
}
