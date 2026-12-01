// Package aac registers AAC in ADTS and MP4 with audio.
package aac

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	"github.com/BeatGlow/audio/codec/aac/bitstream"
	"github.com/BeatGlow/audio/codec/mp4"
	mp4decode "github.com/BeatGlow/audio/codec/mp4/decode"
	"github.com/BeatGlow/audio/codec/pcm"
	"github.com/BeatGlow/audio/internal/tagdata"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func init() {
	audio.Register(audio.Registration{
		Name:        adts.Identifier,
		Probe:       audio.PrefixProbe(adts.HeaderSize, adts.MatchPrefix),
		OpenDecoder: openADTSDecoder,
	})
	audio.Register(audio.Registration{
		Name:        adts.Identifier,
		Probe:       audio.PrefixProbe(12, mp4.MatchPrefix),
		OpenDecoder: mp4decode.OpenDecoder,
	})
}

func openADTSDecoder(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	return pcm.OpenPCM(ctx, input, cfg, adts.Format+"/"+adts.Identifier, bitstream.OpenADTS,
		func(ctx context.Context, input io.Reader) (*bitstream.Decoder, tagdata.Result, error) {
			decoder, err := bitstream.OpenADTS(ctx, input)
			return decoder, tagdata.Result{}, err
		}, nil)
}
