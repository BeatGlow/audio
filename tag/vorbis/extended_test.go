package vorbis_test

import (
	"context"
	"encoding/binary"
	"os"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tag/vorbis"
)

// flacComments returns the VORBIS_COMMENT block of a FLAC file: the block
// layout is from the FLAC format specification (RFC 9639) section 8.1, a
// block type 4 holds the comment payload.
func flacComments(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = data[4:] // "fLaC".
	for len(data) >= 4 {
		last, kind := data[0]&0x80 != 0, data[0]&0x7f
		size := int(binary.BigEndian.Uint32(data) & 0xffffff)
		if kind == 4 {
			return data[4 : 4+size]
		}
		if last {
			break
		}
		data = data[4+size:]
	}
	t.Fatal("no VORBIS_COMMENT block")
	return nil
}

func checkExtended(t *testing.T, m tag.Metadata) {
	t.Helper()
	const (
		releaseTrack = "11111111-1111-4111-8111-111111111111"
		recording    = "22222222-2222-4222-8222-222222222222"
		release      = "33333333-3333-4333-8333-333333333333"
		group        = "44444444-4444-4444-8444-444444444444"
		artistA      = "55555555-5555-4555-8555-555555555555"
		artistB      = "66666666-6666-4666-8666-666666666666"
		albumArtist  = "77777777-7777-4777-8777-777777777777"
	)
	lists := []struct {
		name      string
		got, want []string
	}{
		{"Composers", m.Composers(), []string{"Ludwig Composer", "Second Composer"}},
		{"Performers", m.Performers(), []string{"Jane Doe (piano)", "John Roe (violin)"}},
		{"Conductors", m.Conductors(), []string{"Con Ductor"}},
		{"Labels", m.Labels(), []string{"Harvest", "EMI"}},
		{"CatalogNumbers", m.CatalogNumbers(), []string{"SHDW 411"}},
		{"MusicBrainzArtistIDs", m.MusicBrainzArtistIDs(), []string{artistA, artistB}},
		{"MusicBrainzAlbumArtistIDs", m.MusicBrainzAlbumArtistIDs(), []string{albumArtist}},
	}
	for _, c := range lists {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	texts := []struct {
		name, got, want string
	}{
		{"SortTitle", m.SortTitle(), "Wall, The"},
		{"SortArtist", m.SortArtist(), "Floyd, Pink"},
		{"SortAlbumArtist", m.SortAlbumArtist(), "Pink Floyd Sort"},
		{"OriginalDate", m.OriginalDate(), "1979-11-30"},
		{"DiscSubtitle", m.DiscSubtitle(), "The Trial"},
		{"Comment", m.Comment(), "A comment"},
		{"MusicBrainzTrackID", m.MusicBrainzTrackID(), releaseTrack},
		{"MusicBrainzRecordingID", m.MusicBrainzRecordingID(), recording},
		{"MusicBrainzReleaseID", m.MusicBrainzReleaseID(), release},
		{"MusicBrainzReleaseGroupID", m.MusicBrainzReleaseGroupID(), group},
		{"InitialKey", m.InitialKey(), "Am"},
	}
	for _, c := range texts {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if !m.Compilation() {
		t.Error("Compilation = false")
	}
	if m.BPM() != 120.5 {
		t.Errorf("BPM = %v", m.BPM())
	}
}

// The fixture was made with metaflac --set-tag using the Vorbis column names
// of the Picard tag mapping table, with one lowercase name to check matching.
func TestExtendedFixture(t *testing.T) {
	m, err := vorbis.Parse(flacComments(t, "testdata/extended.flac"))
	if err != nil {
		t.Fatal(err)
	}
	checkExtended(t, m)
}

func TestExtendedRoundTrip(t *testing.T) {
	m, err := vorbis.Parse(flacComments(t, "testdata/extended.flac"))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := vorbis.Encode(context.Background(), m, vorbis.Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	got, err := vorbis.Parse(payload)
	if err != nil {
		t.Fatal(err)
	}
	checkExtended(t, got)
	for _, key := range []tag.Key{tag.Composers, tag.Performers, tag.Labels, tag.MusicBrainzArtistIDs, tag.BPM, tag.InitialKey} {
		if !reflect.DeepEqual(m.Values(key), got.Values(key)) {
			t.Errorf("key %d: %q after, %q before", key, got.Values(key), m.Values(key))
		}
	}
}

// The Vorbis comment field names recommendation lists DESCRIPTION and
// ORGANIZATION, and taggers write INITIALKEY. Matching ignores case.
func TestExtendedAliases(t *testing.T) {
	payload := []byte{0, 0, 0, 0, 4, 0, 0, 0}
	for _, f := range []string{"description=desc", "Organization=Org", "initialkey=C#m", "Bpm=90"} {
		payload = binary.LittleEndian.AppendUint32(payload, uint32(len(f)))
		payload = append(payload, f...)
	}
	m, err := vorbis.Parse(payload)
	if err != nil {
		t.Fatal(err)
	}
	if m.Comment() != "desc" || m.Labels()[0] != "Org" || m.InitialKey() != "C#m" || m.BPM() != 90 {
		t.Errorf("aliases: %q %q %q %v", m.Comment(), m.Labels(), m.InitialKey(), m.BPM())
	}
}
