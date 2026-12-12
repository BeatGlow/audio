package ape_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/internal/ape"
	"github.com/BeatGlow/audio/tag"
)

// Item names of the APEv2 column of the MusicBrainz Picard tag mapping table
// (https://picard-docs.musicbrainz.org/en/latest/_static/MusicBrainz_Picard_Tag_Map.html),
// including its case. APEv2 item keys are case insensitive and multiple values
// are separated by NUL (APEv2 specification, "Item value").
func TestReadTagsExtended(t *testing.T) {
	data := apeV2(
		[2]string{"Composer", "Ludwig Composer\x00Second Composer"},
		[2]string{"Performer", "Jane Doe (piano)"},
		[2]string{"Conductor", "Con Ductor"},
		[2]string{"Titlesort", "Wall, The"},
		[2]string{"Artistsort", "Floyd, Pink"},
		[2]string{"Albumartistsort", "Pink Floyd Sort"},
		[2]string{"Compilation", "1"},
		[2]string{"DiscSubtitle", "The Trial"},
		[2]string{"Label", "Harvest"},
		[2]string{"CatalogNumber", "SHDW 411"},
		[2]string{"Comment", "A comment"},
		[2]string{"musicbrainz_trackid", "recording"},
		[2]string{"musicbrainz_releasetrackid", "release-track"},
		[2]string{"Musicbrainz_Albumid", "release"},
		[2]string{"Musicbrainz_Releasegroupid", "group"},
		[2]string{"Musicbrainz_Artistid", "artist-a\x00artist-b"},
		[2]string{"Musicbrainz_Albumartistid", "album-artist"},
		[2]string{"BPM", "128"},
		[2]string{"Key", "F#m"},
	)
	result, err := ape.ReadTags(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	m := tag.NewMetadata(result.Texts, nil)
	lists := []struct {
		name      string
		got, want []string
	}{
		{"Composers", m.Composers(), []string{"Ludwig Composer", "Second Composer"}},
		{"Performers", m.Performers(), []string{"Jane Doe (piano)"}},
		{"Conductors", m.Conductors(), []string{"Con Ductor"}},
		{"Labels", m.Labels(), []string{"Harvest"}},
		{"CatalogNumbers", m.CatalogNumbers(), []string{"SHDW 411"}},
		{"MusicBrainzArtistIDs", m.MusicBrainzArtistIDs(), []string{"artist-a", "artist-b"}},
		{"MusicBrainzAlbumArtistIDs", m.MusicBrainzAlbumArtistIDs(), []string{"album-artist"}},
	}
	for _, c := range lists {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	texts := []struct{ name, got, want string }{
		{"SortTitle", m.SortTitle(), "Wall, The"},
		{"SortArtist", m.SortArtist(), "Floyd, Pink"},
		{"SortAlbumArtist", m.SortAlbumArtist(), "Pink Floyd Sort"},
		{"DiscSubtitle", m.DiscSubtitle(), "The Trial"},
		{"Comment", m.Comment(), "A comment"},
		{"MusicBrainzTrackID", m.MusicBrainzTrackID(), "release-track"},
		{"MusicBrainzRecordingID", m.MusicBrainzRecordingID(), "recording"},
		{"MusicBrainzReleaseID", m.MusicBrainzReleaseID(), "release"},
		{"MusicBrainzReleaseGroupID", m.MusicBrainzReleaseGroupID(), "group"},
		{"InitialKey", m.InitialKey(), "F#m"},
	}
	for _, c := range texts {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if !m.Compilation() || m.BPM() != 128 {
		t.Errorf("Compilation = %v, BPM = %v", m.Compilation(), m.BPM())
	}
}
