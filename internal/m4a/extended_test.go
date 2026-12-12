package m4a_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/internal/m4a/box"
	"github.com/BeatGlow/audio/media"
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

// dataBox builds a "data" box: a type indicator and a locale, then the value
// (Apple, QuickTime File Format, "Metadata Item Data Atom").
func dataBox(kind uint32, payload []byte) []byte {
	var head [8]byte
	binary.BigEndian.PutUint32(head[:], kind)
	return m4a.AppendBox(nil, "data", head[:], payload)
}

func textItem(atom, value string) []byte {
	return m4a.AppendBox(nil, atom, dataBox(1, []byte(value)))
}

func intItem(atom string, kind uint32, payload ...byte) []byte {
	return m4a.AppendBox(nil, atom, dataBox(kind, payload))
}

// freeformItem builds a "----" item with its "mean" and "name" boxes, each
// preceded by a four-byte version and flags field.
func freeformItem(name string, values ...string) []byte {
	var version [4]byte
	payload := m4a.AppendBox(nil, "mean", version[:], []byte("com.apple.iTunes"))
	payload = m4a.AppendBox(payload, "name", version[:], []byte(name))
	for _, v := range values {
		payload = append(payload, dataBox(1, []byte(v))...)
	}
	return m4a.AppendBox(nil, "----", payload)
}

func readIlst(t *testing.T, items ...[]byte) tag.Metadata {
	t.Helper()
	list := m4a.AppendBox(nil, "ilst", items...)
	meta := m4a.AppendBox(nil, "meta", make([]byte, 4), list)
	file := m4a.AppendBox(nil, "moov", m4a.AppendBox(nil, "udta", meta))
	result, err := box.ReadTags(bytes.NewReader(file), int64(len(file)), 0)
	if err != nil {
		t.Fatal(err)
	}
	return tag.NewMetadata(result.Texts, nil)
}

func checkExtended(t *testing.T, m tag.Metadata, bpm float64) {
	t.Helper()
	lists := []struct {
		name      string
		got, want []string
	}{
		{"Composers", m.Composers(), []string{"Ludwig Composer"}},
		{"Conductors", m.Conductors(), []string{"Con Ductor"}},
		{"Labels", m.Labels(), []string{"Harvest"}},
		{"CatalogNumbers", m.CatalogNumbers(), []string{"SHDW 411"}},
		{"MusicBrainzArtistIDs", m.MusicBrainzArtistIDs(), []string{artistA, artistB}},
		{"MusicBrainzAlbumArtistIDs", m.MusicBrainzAlbumArtistIDs(), []string{albumArtist}},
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
	if m.BPM() != bpm {
		t.Errorf("BPM = %v, want %v", m.BPM(), bpm)
	}
}

// The atom names and freeform names are those of the iTunes MP4 column of the
// MusicBrainz Picard tag mapping table. The integer layout of cpil and tmpo
// (data type 21, one and two bytes) is what ffmpeg writes, see
// TestFFmpegAtoms.
func TestExtendedAtoms(t *testing.T) {
	m := readIlst(t,
		textItem("\xa9wrt", "Ludwig Composer"),
		textItem("sonm", "Wall, The"),
		textItem("soar", "Floyd, Pink"),
		textItem("soaa", "Pink Floyd Sort"),
		textItem("soal", "Album Sort"), // No key for the album sort name.
		intItem("cpil", 21, 1),
		intItem("tmpo", 21, 0, 120),
		textItem("\xa9cmt", "A comment"),
		freeformItem("CONDUCTOR", "Con Ductor"),
		freeformItem("label", "Harvest"), // Matching ignores case.
		freeformItem("CATALOGNUMBER", "SHDW 411"),
		freeformItem("DISCSUBTITLE", "The Trial"),
		freeformItem("ORIGINALDATE", "1979-11-30"),
		freeformItem("initialkey", "Am"),
		freeformItem("MusicBrainz Release Track Id", releaseTrack),
		freeformItem("MusicBrainz Track Id", recording),
		freeformItem("MusicBrainz Album Id", release),
		freeformItem("MusicBrainz Release Group Id", group),
		freeformItem("MusicBrainz Artist Id", artistA, artistB),
		freeformItem("MusicBrainz Album Artist Id", albumArtist),
	)
	checkExtended(t, m, 120)
}

// A tempo that tmpo cannot hold reads from the freeform BPM atom, and an
// implicit-type cpil still reads.
func TestExtendedFreeformBPM(t *testing.T) {
	m := readIlst(t, freeformItem("BPM", "120.5"), intItem("cpil", 0, 1))
	if m.BPM() != 120.5 || !m.Compilation() {
		t.Errorf("BPM = %v, Compilation = %v", m.BPM(), m.Compilation())
	}
}

// ffmpeg 8 wrote this item list for
//
//	ffmpeg -f lavfi -i sine=d=0.1 -c:a aac -metadata composer=Ludwig \
//	  -metadata comment=Cmt -metadata compilation=1 -metadata tmpo=120 out.m4a
//
// (the encoder atom (c)too is dropped here).
func TestFFmpegAtoms(t *testing.T) {
	ilst := []byte("\x00\x00\x00\x1e\xa9wrt\x00\x00\x00\x16data\x00\x00\x00\x01\x00\x00\x00\x00Ludwig" +
		"\x00\x00\x00\x1b\xa9cmt\x00\x00\x00\x13data\x00\x00\x00\x01\x00\x00\x00\x00Cmt" +
		"\x00\x00\x00\x19cpil\x00\x00\x00\x11data\x00\x00\x00\x15\x00\x00\x00\x00\x01" +
		"\x00\x00\x00\x1atmpo\x00\x00\x00\x12data\x00\x00\x00\x15\x00\x00\x00\x00\x00x")
	meta := m4a.AppendBox(nil, "meta", make([]byte, 4), m4a.AppendBox(nil, "ilst", ilst))
	file := m4a.AppendBox(nil, "moov", m4a.AppendBox(nil, "udta", meta))
	result, err := box.ReadTags(bytes.NewReader(file), int64(len(file)), 0)
	if err != nil {
		t.Fatal(err)
	}
	m := tag.NewMetadata(result.Texts, nil)
	if got := m.Composers(); !reflect.DeepEqual(got, []string{"Ludwig"}) {
		t.Errorf("Composers = %q", got)
	}
	if m.Comment() != "Cmt" || !m.Compilation() || m.BPM() != 120 {
		t.Errorf("Comment = %q, Compilation = %v, BPM = %v", m.Comment(), m.Compilation(), m.BPM())
	}
}

func extendedSource(bpm string) tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"A title"}},
		{Key: tag.Composers, Values: []string{"Ludwig Composer"}},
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
		{Key: tag.MusicBrainzArtistIDs, Values: []string{artistA, artistB}},
		{Key: tag.MusicBrainzAlbumArtistIDs, Values: []string{albumArtist}},
		{Key: tag.BPM, Values: []string{bpm}},
		{Key: tag.InitialKey, Values: []string{"Am"}},
	}, nil)
}

func TestExtendedRoundTrip(t *testing.T) {
	for _, c := range []struct {
		bpm  string
		want float64
		atom string // The atom that must hold the tempo.
	}{
		{"120", 120, "tmpo"},
		{"32767", 32767, "tmpo"},
		{"32768", 32768, "BPM"}, // tmpo is signed (data type 21).
		{"120.5", 120.5, "BPM"},
		{"65536", 65536, "BPM"},
	} {
		udta, err := m4a.EncodeMetadata(context.Background(), extendedSource(c.bpm), true)
		if err != nil {
			t.Fatalf("bpm %s: %v", c.bpm, err)
		}
		file := m4a.AppendBox(nil, "moov", udta)
		result, err := box.ReadTags(bytes.NewReader(file), int64(len(file)), 0)
		if err != nil {
			t.Fatal(err)
		}
		checkExtended(t, tag.NewMetadata(result.Texts, nil), c.want)
		n := 0
		for _, f := range result.Texts {
			if f.Key == tag.BPM {
				n++
				if f.Name != c.atom {
					t.Errorf("bpm %s: atom %q, want %q", c.bpm, f.Name, c.atom)
				}
			}
		}
		if n != 1 {
			t.Errorf("bpm %s: %d tempo items, want 1", c.bpm, n)
		}
	}
}

// Picard lists no iTunes atom for performers, so strict mode refuses them and
// the lenient mode drops them.
func TestPerformersNotWritten(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{{Key: tag.Performers, Values: []string{"Jane Doe (piano)"}}}, nil)
	if _, err := m4a.EncodeMetadata(context.Background(), src, true); !errors.Is(err, media.ErrUnsupportedOption) {
		t.Errorf("strict = %v", err)
	}
	udta, err := m4a.EncodeMetadata(context.Background(), src, false)
	if err != nil || udta != nil {
		t.Errorf("lenient = %d bytes, %v", len(udta), err)
	}
}
