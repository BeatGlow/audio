package dsf_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

func richMetadata() tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{
		{Namespace: "id3", Name: "TIT2", Values: []string{"Title"}, Key: tag.Title},
		{Namespace: "id3", Name: "TPE1", Values: []string{"Artist"}, Key: tag.Artists},
		{Namespace: "id3", Name: "TALB", Values: []string{"Album"}, Key: tag.Album},
	}, nil)
}

// TestLeadingTag checks that an ID3v2 tag in front of the file works when
// only the dsf container and the dsd codec are imported.
func TestLeadingTag(t *testing.T) {
	id3, err := tagdata.EncodeID3(context.Background(), richMetadata(), false)
	if err != nil {
		t.Fatal(err)
	}
	plain := dsfFile(t, 64, 44100, 2, 5000, 0)
	data := append(bytes.Clone(id3), plain...)
	b, err := media.NewReader[float64](context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	c, err := media.NewReader[float64](context.Background(), bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if !same(readAll(t, b, 1000), readAll(t, c, 1000)) {
		t.Fatal("PCM differs with a leading tag")
	}
	if got := b.(interface{ Metadata() tag.Metadata }).Metadata().Title(); got != "Title" {
		t.Fatalf("title = %q", got)
	}
}
