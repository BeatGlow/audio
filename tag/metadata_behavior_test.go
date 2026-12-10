package tag_test

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/tag"
)

func vorbis(key tag.Key, scope tag.Scope, values ...string) tag.SourceTag {
	return tag.SourceTag{Namespace: "vorbis", Key: key, Scope: scope, Values: values}
}

// Callers read normalized fields through the typed accessors. If scope
// precedence breaks, a track title is replaced by the file-level one, and
// album fields lose to track fields.
func TestMetadataAccessorsPreferMostSpecificScope(t *testing.T) {
	m := tag.NewMetadata([]tag.SourceTag{
		vorbis(tag.Title, tag.ScopeFile, "File title"),
		vorbis(tag.Title, tag.ScopeTrack, "Track title"),
		vorbis(tag.Album, tag.ScopeTrack, "Track album"),
		vorbis(tag.Album, tag.ScopeAlbum, "Real album"),
		vorbis(tag.Artists, tag.ScopeFile, "Ignored"),
		vorbis(tag.Artists, tag.ScopeTrack, "A", "", "B"),
		vorbis(tag.AlbumArtists, tag.ScopeAlbum, "Band"),
		vorbis(tag.Genres, tag.ScopeFile, "Rock", "Pop"),
		vorbis(tag.Date, tag.ScopeFile, "1999-05-01"),
	}, nil)
	if got := m.Title(); got != "Track title" {
		t.Errorf("Title = %q", got)
	}
	if got := m.Album(); got != "Real album" {
		t.Errorf("Album = %q", got)
	}
	if got, want := m.Artists(), []string{"A", "B"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Artists = %q, want %q (empty values dropped, lower scope ignored)", got, want)
	}
	if got, want := m.AlbumArtists(), []string{"Band"}; !reflect.DeepEqual(got, want) {
		t.Errorf("AlbumArtists = %q", got)
	}
	if got, want := m.Genres(), []string{"Rock", "Pop"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Genres = %q", got)
	}
	if got := m.Date(); got != "1999-05-01" {
		t.Errorf("Date = %q", got)
	}
}

// Track and disc positions are written as "n/total" by Vorbis and ID3. Players
// show the number and the total, so both must be parsed and bad values must
// read as unknown rather than zero or garbage.
func TestMetadataNumberAndCountParsing(t *testing.T) {
	tests := []struct {
		name       string
		field      tag.SourceTag
		track      int
		trackCount int
		discNum    int
	}{
		{"position and total", vorbis(tag.TrackNumber, tag.ScopeFile, "3/12"), 3, 12, 0},
		{"position only", vorbis(tag.TrackNumber, tag.ScopeFile, "7"), 7, 0, 0},
		{"zero is unknown", vorbis(tag.TrackNumber, tag.ScopeFile, "0/10"), 0, 0, 0},
		{"not a number", vorbis(tag.TrackNumber, tag.ScopeFile, "abc"), 0, 0, 0},
		{"disc position", vorbis(tag.DiscNumber, tag.ScopeFile, "2/3"), 0, 0, 2},
		{"total from other namespace is not guessed", tag.SourceTag{Namespace: "mp4", Key: tag.TrackNumber, Values: []string{"3/12"}}, 3, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tag.NewMetadata([]tag.SourceTag{tt.field}, nil)
			if got := m.TrackNumber(); got != tt.track {
				t.Errorf("TrackNumber = %d, want %d", got, tt.track)
			}
			if got := m.TrackCount(); got != tt.trackCount {
				t.Errorf("TrackCount = %d, want %d", got, tt.trackCount)
			}
			if got := m.DiscNumber(); got != tt.discNum {
				t.Errorf("DiscNumber = %d, want %d", got, tt.discNum)
			}
		})
	}
	m := tag.NewMetadata([]tag.SourceTag{vorbis(tag.DiscNumber, tag.ScopeFile, "1/2"), vorbis(tag.DiscCount, tag.ScopeFile, "5")}, nil)
	if got := m.DiscCount(); got != 5 {
		t.Errorf("explicit DiscCount = %d, want 5 over the total inside the position", got)
	}
}

// A fallback source (for example a sidecar file) fills gaps without
// overriding the primary decoder's tags, and keeps both artwork lists.
func TestWithFallbackKeepsPrimaryValues(t *testing.T) {
	art := func(desc string) tag.Artwork {
		return tag.NewArtwork("image/png", tag.ArtworkFront, desc, 1, nil)
	}
	primary := tag.NewMetadata([]tag.SourceTag{vorbis(tag.Title, tag.ScopeFile, "Primary")}, []tag.Artwork{art("p")})
	fallback := tag.NewMetadata([]tag.SourceTag{
		vorbis(tag.Title, tag.ScopeFile, "Fallback"),
		vorbis(tag.Album, tag.ScopeFile, "Fallback album"),
	}, []tag.Artwork{art("f")})

	m := tag.WithFallback(primary, fallback)
	if got := m.Title(); got != "Primary" {
		t.Errorf("Title = %q, want the primary value", got)
	}
	if got := m.Album(); got != "Fallback album" {
		t.Errorf("Album = %q, want the fallback to fill the gap", got)
	}
	if got := len(m.SourceTags()); got != 3 {
		t.Errorf("SourceTags = %d, want both sources kept", got)
	}
	if a := m.Artwork(); len(a) != 2 || a[0].Description != "p" || a[1].Description != "f" {
		t.Errorf("Artwork = %+v, want primary then fallback", a)
	}
	if got := tag.WithFallback(primary, tag.Metadata{}).Title(); got != "Primary" {
		t.Errorf("empty fallback changed Title to %q", got)
	}
	if got := tag.WithFallback(tag.Metadata{}, fallback).Title(); got != "Fallback" {
		t.Errorf("empty primary: Title = %q", got)
	}
}

// Metadata snapshots are shared between goroutines; mutating a returned copy
// must not change what later readers see.
func TestMetadataReturnsCopies(t *testing.T) {
	m := tag.NewMetadata([]tag.SourceTag{vorbis(tag.Artists, tag.ScopeFile, "A")}, nil)
	tags := m.SourceTags()
	tags[0].Values[0] = "changed"
	if got := m.Artists(); got[0] != "A" {
		t.Fatalf("Artists = %q after caller edited SourceTags", got)
	}
}

// Artwork.Open reports a canceled context and an artwork without a reader as
// distinct, checkable errors.
func TestArtworkOpenErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	withReader := tag.NewArtwork("image/png", tag.ArtworkFront, "", 0, func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("x")), nil
	})
	if _, err := withReader.Open(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: err = %v", err)
	}
	if _, err := (tag.Artwork{}).Open(context.Background()); !errors.Is(err, io.EOF) {
		t.Errorf("no reader: err = %v, want io.EOF", err)
	}
}
