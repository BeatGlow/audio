package id3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tag/id3"
)

func sampleMetadata() tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}, Scope: tag.ScopeTrack},
		{Key: tag.Artists, Values: []string{"First", "Second"}, Scope: tag.ScopeTrack},
		{Key: tag.Album, Values: []string{"An album"}, Scope: tag.ScopeAlbum},
	}, nil)
}

func TestEncodeThenParse(t *testing.T) {
	data, err := id3.Encode(t.Context(), sampleMetadata(), id3.Options{})
	if err != nil || len(data) == 0 {
		t.Fatalf("encode: %d bytes, %v", len(data), err)
	}
	// Audio after the tag must not matter.
	input := append(slices.Clone(data), "audio"...)
	m, n, err := id3.Parse(t.Context(), bytes.NewReader(input), int64(len(input)))
	if err != nil {
		t.Fatal(err)
	}
	if n != int64(len(data)) {
		t.Fatalf("tag length %d, want %d", n, len(data))
	}
	if m.Title() != "A title" || !slices.Equal(m.Artists(), []string{"First", "Second"}) || m.Album() != "An album" {
		t.Fatalf("parsed %q %v %q", m.Title(), m.Artists(), m.Album())
	}
}

func TestEncodeWithoutFieldsIsEmpty(t *testing.T) {
	data, err := id3.Encode(t.Context(), tag.Metadata{}, id3.Options{Strict: true})
	if err != nil || data != nil {
		t.Fatalf("encode empty: %x, %v", data, err)
	}
}

func TestEncodeStrictRejectsUnsupported(t *testing.T) {
	m := tag.NewMetadata([]tag.SourceTag{{Key: tag.NowPlaying, Values: []string{"x"}, Scope: tag.ScopeStream}}, nil)
	if _, err := id3.Encode(t.Context(), m, id3.Options{Strict: true}); !errors.Is(err, media.ErrUnsupportedOption) {
		t.Fatalf("strict encode: %v, want unsupported option", err)
	}
	if _, err := id3.Encode(t.Context(), m, id3.Options{}); err != nil {
		t.Fatalf("lenient encode: %v", err)
	}
}

func TestParseFailures(t *testing.T) {
	data, err := id3.Encode(t.Context(), sampleMetadata(), id3.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		input []byte
		want  error
	}{
		{"empty", nil, id3.ErrNoTag},
		{"not a tag", []byte("RIFFxxxxxxxxxxxx"), id3.ErrNoTag},
		{"short header", []byte("ID3\x04"), id3.ErrNoTag},
		{"invalid header", []byte("ID3\xff\x00\x00\x00\x00\x00\x00"), id3.ErrNoTag},
		{"cut tag", data[:len(data)-1], io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, n, err := id3.Parse(t.Context(), bytes.NewReader(tc.input), int64(len(tc.input)))
			if !errors.Is(err, tc.want) || n != 0 {
				t.Fatalf("parse: length %d, error %v, want %v", n, err, tc.want)
			}
		})
	}
	if _, _, err := id3.Parse(nil, bytes.NewReader(data), int64(len(data))); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Fatalf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := id3.Parse(ctx, bytes.NewReader(data), int64(len(data))); err == nil {
		t.Fatal("canceled context parsed")
	}
}
