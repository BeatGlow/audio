package flac_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
	"github.com/BeatGlow/audio/media/container/ogg"
	"github.com/BeatGlow/audio/tag"
)

// BenchmarkMetadataWrite opens and closes a writer with no frames, to a
// forward-only destination, with 16 KB of comments and a 1 MiB picture.
// An unknown picture has an artwork reader with no declared length.
func BenchmarkMetadataWrite(b *testing.B) {
	format := signedFormat(44100, audio.StereoLayout, 16)
	text := []tag.SourceTag{{Key: tag.Title, Values: []string{strings.Repeat("x", 16000)}}}
	picture := bytes.Repeat([]byte{0x89, 0x50, 0x4e, 0x47}, 1<<18)
	open := func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(picture)), nil
	}
	withPicture := func(size int64) tag.Metadata {
		return tag.NewMetadata(text, []tag.Artwork{
			tag.NewArtwork("image/png", tag.ArtworkFront, "", size, open),
		})
	}
	found, ok := media.LookupCodec(flac.CodecFLAC)
	if !ok {
		b.Fatal("flac codec not registered")
	}
	for _, container := range []struct {
		name string
		mux  media.MuxContainer
	}{
		{"native", flac.Container{}},
		{"ogg", ogg.Container{}},
	} {
		for _, tc := range []struct {
			name     string
			metadata tag.Metadata
		}{
			{"empty", tag.Metadata{}},
			{"comments", tag.NewMetadata(text, nil)},
			{"known-picture", withPicture(int64(len(picture)))},
			{"unknown-picture", withPicture(-1)},
		} {
			b.Run(container.name+"/"+tc.name, func(b *testing.B) {
				option := media.WithMetadata(tc.metadata)
				b.ReportAllocs()
				for b.Loop() {
					w, err := media.NewWriter[int16](b.Context(), io.Discard, container.mux,
						found.(media.EncodeCodec), format, option, media.WithStrictMetadata())
					if err != nil {
						b.Fatal(err)
					}
					if err := w.Close(); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
