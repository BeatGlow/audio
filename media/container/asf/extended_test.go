package asf

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"
	"unicode/utf16"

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

func utf16z(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s + "\x00")) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

func headerObject(guid string, body []byte) []byte {
	b := []byte(guid)
	b = binary.LittleEndian.AppendUint64(b, uint64(24+len(body)))
	return append(b, body...)
}

// Extended Content Description Object (ASF Specification 01.20.05, section
// 3.11): a count, then per descriptor the name length and name, the value type
// (0 Unicode string, 2 BOOL, 3 DWORD), the value length and the value.
func descriptors(items ...[3]any) []byte {
	b := binary.LittleEndian.AppendUint16(nil, uint16(len(items)))
	for _, it := range items {
		name := utf16z(it[0].(string))
		b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
		b = append(b, name...)
		kind := it[1].(uint16)
		var value []byte
		switch v := it[2].(type) {
		case string:
			value = utf16z(v)
		case uint32:
			value = binary.LittleEndian.AppendUint32(nil, v)
		}
		b = binary.LittleEndian.AppendUint16(b, kind)
		b = binary.LittleEndian.AppendUint16(b, uint16(len(value)))
		b = append(b, value...)
	}
	return b
}

// A header with a Content Description Object and an Extended Content
// Description Object, which the reader parses without any stream.
func TestExtendedAttributes(t *testing.T) {
	// Content Description Object (section 3.10): five lengths, then Title,
	// Author, Copyright, Description and Rating in UTF-16.
	title, author, desc := utf16z("A title"), utf16z("An artist"), utf16z("A comment")
	var content []byte
	for _, n := range []int{len(title), len(author), 0, len(desc), 0} {
		content = binary.LittleEndian.AppendUint16(content, uint16(n))
	}
	content = append(append(append(content, title...), author...), desc...)
	extended := descriptors(
		[3]any{"WM/Composer", uint16(0), "Ludwig Composer"},
		[3]any{"WM/Conductor", uint16(0), "Con Ductor"},
		[3]any{"WM/Publisher", uint16(0), "Harvest"},
		[3]any{"WM/CatalogNo", uint16(0), "SHDW 411"},
		[3]any{"WM/SetSubTitle", uint16(0), "The Trial"},
		[3]any{"WM/OriginalReleaseTime", uint16(0), "1979-11-30"},
		[3]any{"WM/BeatsPerMinute", uint16(3), uint32(120)},
		[3]any{"WM/InitialKey", uint16(0), "Am"},
		[3]any{"WM/TitleSortOrder", uint16(0), "Wall, The"},
		[3]any{"WM/ArtistSortOrder", uint16(0), "Floyd, Pink"},
		[3]any{"WM/AlbumArtistSortOrder", uint16(0), "Pink Floyd Sort"},
		[3]any{"WM/IsCompilation", uint16(2), uint32(1)},
		[3]any{"MusicBrainz/Release Track Id", uint16(0), releaseTrack},
		[3]any{"MusicBrainz/Track Id", uint16(0), recording},
		[3]any{"MusicBrainz/Album Id", uint16(0), release},
		[3]any{"MusicBrainz/Release Group Id", uint16(0), group},
		[3]any{"MusicBrainz/Artist Id", uint16(0), artistA},
		[3]any{"musicbrainz/artist id", uint16(0), artistB},
		[3]any{"MusicBrainz/Album Artist Id", uint16(0), albumArtist},
	)
	objects := append(headerObject(asfContentGUID, content), headerObject(asfExtendedTagsGUID, extended)...)
	file := []byte(signature)
	file = binary.LittleEndian.AppendUint64(file, uint64(asfFileHeader+len(objects)))
	file = binary.LittleEndian.AppendUint32(file, 2)
	file = append(file, 1, 2)
	file = append(file, objects...)

	info, err := readHeader(bytes.NewReader(file), int64(len(file)), true)
	if err != nil {
		t.Fatal(err)
	}
	m := tag.NewMetadata(info.Metadata.Texts, nil)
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
	if m.BPM() != 120 {
		t.Errorf("BPM = %v", m.BPM())
	}
}

// BOOL is a WORD in a Metadata Object and a DWORD elsewhere; false is zero.
func TestBoolValues(t *testing.T) {
	var h header
	for _, c := range []struct {
		data []byte
		want string
	}{
		{[]byte{1, 0, 0, 0}, "1"}, {[]byte{0, 0, 0, 0}, "0"}, {[]byte{1, 0}, "1"}, {[]byte{0, 0}, "0"},
	} {
		h.Metadata.Texts = nil
		h.addTag("WM/IsCompilation", 2, c.data)
		if len(h.Metadata.Texts) != 1 || h.Metadata.Texts[0].Values[0] != c.want || h.Metadata.Texts[0].Key != tag.Compilation {
			t.Errorf("BOOL %v = %+v, want %q", c.data, h.Metadata.Texts, c.want)
		}
	}
}
