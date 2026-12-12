package matroska_test

import (
	"bytes"
	"context"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/matroska"
	"github.com/BeatGlow/audio/tag"
)

const (
	releaseTrack = "11111111-1111-4111-8111-111111111111"
	recording    = "22222222-2222-4222-8222-222222222222"
	release      = "33333333-3333-4333-8333-333333333333"
	group        = "44444444-4444-4444-8444-444444444444"
	artistA      = "55555555-5555-4555-8555-555555555555"
	artistB      = "66666666-6666-4666-8666-666666666666"
	albumArtist  = "77777777-7777-4777-8777-777777777777"
)

// checkExtended reads every accessor. The fixture has no sort names, which
// need nested tags that ffmpeg cannot write, so they are checked separately.
func checkExtended(t *testing.T, m tag.Metadata, performers []string, sorts bool) {
	t.Helper()
	lists := []struct {
		name      string
		got, want []string
	}{
		{"Composers", m.Composers(), []string{"Ludwig Composer"}},
		{"Performers", m.Performers(), performers},
		{"Conductors", m.Conductors(), []string{"Con Ductor"}},
		{"Labels", m.Labels(), []string{"Harvest"}},
		{"CatalogNumbers", m.CatalogNumbers(), []string{"SHDW 411"}},
		{"MusicBrainzArtistIDs", m.MusicBrainzArtistIDs(), []string{artistA}},
		{"MusicBrainzAlbumArtistIDs", m.MusicBrainzAlbumArtistIDs(), []string{albumArtist}},
	}
	for _, c := range lists {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	texts := []struct{ name, got, want string }{
		{"OriginalDate", m.OriginalDate(), "1979-11-30"},
		{"DiscSubtitle", m.DiscSubtitle(), "The Trial"},
		{"Comment", m.Comment(), "A comment"},
		{"MusicBrainzTrackID", m.MusicBrainzTrackID(), releaseTrack},
		{"MusicBrainzRecordingID", m.MusicBrainzRecordingID(), recording},
		{"MusicBrainzReleaseID", m.MusicBrainzReleaseID(), release},
		{"MusicBrainzReleaseGroupID", m.MusicBrainzReleaseGroupID(), group},
		{"InitialKey", m.InitialKey(), "Am"},
	}
	if sorts {
		texts = append(texts, struct{ name, got, want string }{"SortTitle", m.SortTitle(), "Wall, The"},
			struct{ name, got, want string }{"SortArtist", m.SortArtist(), "Floyd, Pink"},
			struct{ name, got, want string }{"SortAlbumArtist", m.SortAlbumArtist(), "Pink Floyd Sort"})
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

// extended.mka was made with ffmpeg, whose Matroska muxer writes -metadata
// names verbatim as global tags (no target, so the album level):
//
//	ffmpeg -f lavfi -i sine=d=0.05 -c:a pcm_s16le -ar 8000 -ac 1 \
//	  -metadata COMPOSER="Ludwig Composer" -metadata CONDUCTOR="Con Ductor" \
//	  -metadata LEAD_PERFORMER="Jane Doe (piano)" -metadata LABEL=Harvest \
//	  -metadata CATALOG_NUMBER="SHDW 411" -metadata COMMENT="A comment" \
//	  -metadata BPM=120.5 -metadata INITIAL_KEY=Am -metadata COMPILATION=1 \
//	  -metadata ORIGINALDATE=1979-11-30 -metadata DISCSUBTITLE="The Trial" \
//	  -metadata MUSICBRAINZ_RELEASETRACKID=... (and the other MUSICBRAINZ_* names) \
//	  -metadata TITLE=T extended.mka
//
// The names are official in the Matroska tagging specification except
// COMPILATION, ORIGINALDATE, DISCSUBTITLE and MUSICBRAINZ_*, which are the
// Vorbis names of the MusicBrainz Picard tag mapping table.
func TestExtendedFixture(t *testing.T) {
	info, err := media.Probe(context.Background(), bytes.NewReader(readFile(t, "testdata/extended.mka")))
	if err != nil {
		t.Fatal(err)
	}
	m := tag.WithFallback(info.Streams[0].Metadata, info.Metadata)
	checkExtended(t, m, []string{"Jane Doe (piano)"}, false)
}

func extendedSource() tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Key: tag.Artists, Values: []string{"An artist"}},
		{Key: tag.AlbumArtists, Values: []string{"An album artist"}},
		{Key: tag.Composers, Values: []string{"Ludwig Composer"}},
		{Key: tag.Performers, Values: []string{"Jane Doe (piano)"}},
		{Key: tag.Conductors, Values: []string{"Con Ductor"}},
		{Key: tag.SortTitle, Values: []string{"Wall, The"}},
		{Key: tag.SortArtist, Values: []string{"Floyd, Pink"}},
		{Key: tag.SortAlbumArtist, Values: []string{"Pink Floyd Sort"}},
		{Key: tag.Compilation, Values: []string{"1"}},
		{Key: tag.OriginalDate, Values: []string{"1979-11-30"}},
		{Key: tag.DiscSubtitle, Values: []string{"The Trial"}},
		{Key: tag.Labels, Values: []string{"Harvest"}},
		{Key: tag.CatalogNumbers, Values: []string{"SHDW 411"}},
		{Key: tag.Comment, Values: []string{"A comment"}},
		{Key: tag.MusicBrainzTrackID, Values: []string{releaseTrack}},
		{Key: tag.MusicBrainzRecordingID, Values: []string{recording}},
		{Key: tag.MusicBrainzReleaseID, Values: []string{release}},
		{Key: tag.MusicBrainzReleaseGroupID, Values: []string{group}},
		{Key: tag.MusicBrainzArtistIDs, Values: []string{artistA}},
		{Key: tag.MusicBrainzAlbumArtistIDs, Values: []string{albumArtist}},
		{Key: tag.BPM, Values: []string{"120.5"}},
		{Key: tag.InitialKey, Values: []string{"Am"}},
	}, nil)
}

func muxExtended(t *testing.T, src tag.Metadata, strict bool) tag.Metadata {
	t.Helper()
	pcm := encodeStream[int32](t, "pcm-s16le", format(audio.SignedPCM, 16, 44100, audio.StereoLayout), 100)
	var out memFile
	m, err := matroska.Container{}.NewMuxer(context.Background(), &out, media.MuxOptions{Metadata: src, Strict: strict})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddStream(pcm.stream); err != nil {
		t.Fatal(err)
	}
	for _, p := range pcm.packets {
		if err := m.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Finish([]media.Stream{pcm.stream}); err != nil {
		t.Fatal(err)
	}
	info, err := media.Probe(context.Background(), bytes.NewReader(out.buf))
	if err != nil {
		t.Fatal(err)
	}
	return tag.WithFallback(info.Streams[0].Metadata, info.Metadata)
}

func TestExtendedRoundTrip(t *testing.T) {
	for _, strict := range []bool{true, false} {
		got := muxExtended(t, extendedSource(), strict)
		checkExtended(t, got, []string{"Jane Doe (piano)"}, true)
		if got.First(tag.Title) != "A title" || got.First(tag.Artists) != "An artist" || got.First(tag.AlbumArtists) != "An album artist" {
			t.Errorf("strict=%v: title %q, artist %q, album artist %q", strict,
				got.First(tag.Title), got.First(tag.Artists), got.First(tag.AlbumArtists))
		}
		// The sort forms are children of their tags, not tags of their own.
		for _, f := range got.SourceTags() {
			if f.Name == "SORT_WITH" && f.Qualifier == "" {
				t.Errorf("strict=%v: SORT_WITH without a parent", strict)
			}
		}
	}
}

// A sort name without the tag it sorts is written under an empty parent.
func TestSortWithoutParent(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{{Key: tag.SortTitle, Values: []string{"Wall, The"}}}, nil)
	got := muxExtended(t, src, true)
	if got.SortTitle() != "Wall, The" || got.First(tag.Title) != "" {
		t.Errorf("SortTitle = %q, Title = %q", got.SortTitle(), got.First(tag.Title))
	}
}
