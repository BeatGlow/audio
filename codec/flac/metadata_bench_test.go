package flac_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/flac"
	"github.com/BeatGlow/audio/tag"
)

func BenchmarkFLACMetadataWrite(b *testing.B) {
	format := audio.Format{
		RateHz: 44100, Layout: audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	text := tag.SourceTag{Key: tag.Title, Values: []string{strings.Repeat("x", 16000)}}
	picture := bytes.Repeat([]byte{0x89, 0x50, 0x4e, 0x47}, 1<<18)
	open := func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(picture)), nil
	}
	for _, spec := range []audio.EncoderSpec{flac.Native{}, flac.Ogg{}} {
		for _, tc := range []struct {
			name     string
			metadata tag.Metadata
		}{
			{name: "empty"},
			{name: "comments", metadata: tag.NewMetadata([]tag.SourceTag{text}, nil)},
			{name: "known-picture", metadata: tag.NewMetadata([]tag.SourceTag{text}, []tag.Artwork{
				tag.NewArtwork("image/png", tag.ArtworkFront, "", int64(len(picture)), open),
			})},
			{name: "unknown-picture", metadata: tag.NewMetadata([]tag.SourceTag{text}, []tag.Artwork{
				tag.NewArtwork("image/png", tag.ArtworkFront, "", -1, open),
			})},
		} {
			b.Run(fmt.Sprintf("%T/%s", spec, tc.name), func(b *testing.B) {
				option := audio.WithEncodeMetadata(tc.metadata)
				b.ReportAllocs()
				for b.Loop() {
					enc, err := audio.NewEncoder[int16](b.Context(), io.Discard, spec, format, option)
					if err != nil {
						b.Fatal(err)
					}
					if err := enc.Close(); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
