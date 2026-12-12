package id3_test

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tag/id3"
)

const (
	mbRecording   = "22222222-2222-4222-8222-222222222222"
	mbReleaseTrk  = "11111111-1111-4111-8111-111111111111"
	mbRelease     = "33333333-3333-4333-8333-333333333333"
	mbGroup       = "44444444-4444-4444-8444-444444444444"
	mbArtistA     = "55555555-5555-4555-8555-555555555555"
	mbArtistB     = "66666666-6666-4666-8666-666666666666"
	mbAlbumArtist = "77777777-7777-4777-8777-777777777777"
)

// frame builds an ID3v2.3 or ID3v2.4 frame: a 10 byte header of the identifier,
// the size and two flag bytes (ID3v2.4 section 4, ID3v2.3 section 3.3). The
// v2.4 size is synchsafe (ID3v2.4 section 3.1).
func frame(version byte, id string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	out := []byte(id)
	if version == 4 {
		out = append(out, byte(len(body)>>21&0x7f), byte(len(body)>>14&0x7f), byte(len(body)>>7&0x7f), byte(len(body)&0x7f))
	} else {
		out = append(out, byte(len(body)>>24), byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
	}
	out = append(out, 0, 0)
	return append(out, body...)
}

// text is a text information frame (ID3v2.4 section 4.2): the encoding byte,
// 3 for UTF-8 or 0 for ISO-8859-1, then NUL separated strings.
func text(version byte, id string, encoding byte, values ...string) []byte {
	payload := []byte{encoding}
	for i, v := range values {
		if i > 0 {
			payload = append(payload, 0)
		}
		payload = append(payload, v...)
	}
	return frame(version, id, payload)
}

// userText is a TXXX frame (section 4.2.6): the encoding, the description, a
// NUL and the values.
func userText(version byte, description string, values ...string) []byte {
	return text(version, "TXXX", 3, append([]string{description}, values...)...)
}

// tagOf wraps frames in an ID3v2 header (ID3v2.4 section 3.1).
func tagOf(version byte, frames ...[]byte) []byte {
	body := bytes.Join(frames, nil)
	n := len(body)
	out := []byte{'I', 'D', '3', version, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
	return append(out, body...)
}

func parse(t *testing.T, data []byte) tag.Metadata {
	t.Helper()
	m, _, err := id3.Parse(t.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func checkExtended(t *testing.T, m tag.Metadata) {
	t.Helper()
	lists := []struct {
		name      string
		got, want []string
	}{
		{"Composers", m.Composers(), []string{"Ludwig Composer", "Second Composer"}},
		{"Performers", m.Performers(), []string{"Jane Doe (piano)", "John Roe (violin)", "Ann Bare"}},
		{"Conductors", m.Conductors(), []string{"Con Ductor"}},
		{"Labels", m.Labels(), []string{"Harvest", "EMI"}},
		{"CatalogNumbers", m.CatalogNumbers(), []string{"SHDW 411"}},
		{"MusicBrainzArtistIDs", m.MusicBrainzArtistIDs(), []string{mbArtistA, mbArtistB}},
		{"MusicBrainzAlbumArtistIDs", m.MusicBrainzAlbumArtistIDs(), []string{mbAlbumArtist}},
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
		{"OriginalDate", m.OriginalDate(), "1979"},
		{"DiscSubtitle", m.DiscSubtitle(), "The Trial"},
		{"Comment", m.Comment(), "A comment"},
		{"MusicBrainzTrackID", m.MusicBrainzTrackID(), mbReleaseTrk},
		{"MusicBrainzRecordingID", m.MusicBrainzRecordingID(), mbRecording},
		{"MusicBrainzReleaseID", m.MusicBrainzReleaseID(), mbRelease},
		{"MusicBrainzReleaseGroupID", m.MusicBrainzReleaseGroupID(), mbGroup},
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

// common holds the frames the two versions share, with the identifiers of the
// Picard tag mapping table. TSO2 and TCMP are iTunes extensions.
func common(v byte) [][]byte {
	return [][]byte{
		text(v, "TCOM", 3, "Ludwig Composer", "Second Composer"),
		text(v, "TPE3", 3, "Con Ductor"),
		text(v, "TSOT", 3, "Wall, The"),
		text(v, "TSOP", 3, "Floyd, Pink"),
		text(v, "TSO2", 3, "Pink Floyd Sort"),
		text(v, "TCMP", 3, "1"),
		text(v, "TPUB", 3, "Harvest", "EMI"),
		text(v, "TBPM", 3, "120"),
		text(v, "TKEY", 3, "Am"),
		userText(v, "CATALOGNUMBER", "SHDW 411"),
		userText(v, "MusicBrainz Release Track Id", mbReleaseTrk),
		userText(v, "MusicBrainz Album Id", mbRelease),
		userText(v, "MusicBrainz Release Group Id", mbGroup),
		userText(v, "MusicBrainz Artist Id", mbArtistA, mbArtistB),
		userText(v, "MusicBrainz Album Artist Id", mbAlbumArtist),
		// UFID (ID3v2.4 section 4.1): owner, NUL, identifier.
		frame(v, "UFID", []byte("http://musicbrainz.org\x00"+mbRecording)),
		// An unrelated UFID owner has no key.
		frame(v, "UFID", []byte("http://other.example\x00abc")),
		// COMM (section 4.10): encoding, language, description, NUL, text.
		// The first frame has a description and is not the comment.
		frame(v, "COMM", []byte{3, 'e', 'n', 'g'}, []byte("iTunNORM\x00 0000"), nil),
		frame(v, "COMM", []byte{0, 'd', 'e', 'u', 0}, []byte("A comment")),
	}
}

// ID3v2.4: TMCL holds role and name pairs (section 4.2.2), and TDOR the
// original release time (section 4.2.5).
func TestExtendedV24(t *testing.T) {
	frames := append(common(4),
		text(4, "TMCL", 3, "piano", "Jane Doe", "violin", "John Roe", "", "Ann Bare"),
		text(4, "TDOR", 3, "1979"),
		text(4, "TSST", 3, "The Trial"),
	)
	checkExtended(t, parse(t, tagOf(4, frames...)))
}

// ID3v2.3: IPLS holds involvement and person pairs (section 4.4), and TORY
// the original release year (section 4.2.1). TSST is an ID3v2.4 frame that
// Picard does not write to v2.3, and is read anyway.
func TestExtendedV23(t *testing.T) {
	frames := append(common(3),
		text(3, "IPLS", 3, "piano", "Jane Doe", "violin", "John Roe", "", "Ann Bare"),
		text(3, "TORY", 3, "1979"),
		text(3, "TSST", 3, "The Trial"),
	)
	checkExtended(t, parse(t, tagOf(3, frames...)))
}

// ID3v2.3 and ID3v2.2 separate several people in a text frame with "/"
// (ID3v2.3 section 4.2.1, ID3v2.2 section 4.2.1), as Picard writes them to
// v2.3. TPE1 stays whole so that a credit such as "AC/DC" survives. ID3v2.4
// separates values with NUL (section 4.2) and keeps "/" in a name.
func TestSlashSeparatedPeople(t *testing.T) {
	for _, c := range []struct {
		version   byte
		composer  string
		composers []string
	}{
		{3, "Ludwig van Beethoven/Franz Liszt", []string{"Ludwig van Beethoven", "Franz Liszt"}},
		{4, "Ludwig van Beethoven/Franz Liszt", []string{"Ludwig van Beethoven/Franz Liszt"}},
	} {
		m := parse(t, tagOf(c.version,
			text(c.version, "TCOM", 3, c.composer),
			text(c.version, "TPE1", 3, "AC/DC"),
		))
		if got := m.Composers(); !reflect.DeepEqual(got, c.composers) {
			t.Errorf("v2.%d: Composers = %q, want %q", c.version, got, c.composers)
		}
		if got := m.Artists(); !reflect.DeepEqual(got, []string{"AC/DC"}) {
			t.Errorf("v2.%d: Artists = %q", c.version, got)
		}
	}
	// ID3v2.2 TCM: a 6 byte frame header of identifier and size (section 3.2).
	body := append([]byte{0}, "A/B"...)
	frame22 := append([]byte{'T', 'C', 'M', 0, 0, byte(len(body))}, body...)
	if got := parse(t, tagOf(2, frame22)).Composers(); !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Errorf("v2.2: Composers = %q", got)
	}
}

// TBPM holds an integer (ID3v2.4 section 4.2.3). Strict mode refuses a
// fractional BPM, and the lenient mode rounds it.
func TestFractionalBPM(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{{Key: tag.BPM, Values: []string{"120.5"}}}, nil)
	if _, err := id3.Encode(t.Context(), src, id3.Options{Strict: true}); !errors.Is(err, media.ErrUnsupportedOption) {
		t.Fatalf("strict: %v", err)
	}
	data, err := id3.Encode(t.Context(), src, id3.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := parse(t, data).BPM(); got != 121 {
		t.Errorf("BPM = %v, want 121", got)
	}
}

// A written comment has no known language, which the ID3v2.4 main structure
// document, section 4, marks "XXX".
func TestCommentLanguageUnknown(t *testing.T) {
	src := tag.NewMetadata([]tag.SourceTag{{Key: tag.Comment, Values: []string{"hi"}}}, nil)
	data, err := id3.Encode(t.Context(), src, id3.Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("COMM")) || !bytes.Contains(data, []byte("\x03XXX\x00hi")) {
		t.Errorf("COMM frame lacks language XXX: %q", data)
	}
}

// A comment in a second language is taken when it is the first without a
// description, and ISO-8859-1 text is decoded.
func TestCommentAnyLanguage(t *testing.T) {
	data := tagOf(4, frame(4, "COMM", []byte{0, 'f', 'r', 'a', 0}, []byte("caf\xe9")))
	if got := parse(t, data).Comment(); got != "café" {
		t.Errorf("Comment = %q", got)
	}
}

func TestExtendedRoundTrip(t *testing.T) {
	frames := append(common(4),
		text(4, "TMCL", 3, "piano", "Jane Doe", "violin", "John Roe", "", "Ann Bare"),
		text(4, "TDOR", 3, "1979"),
		text(4, "TSST", 3, "The Trial"),
	)
	parsed := parse(t, tagOf(4, frames...))
	// Strict mode refuses the unrelated UFID and the described COMM frame.
	var keyed []tag.SourceTag
	for _, f := range parsed.SourceTags() {
		if f.Key != tag.Unknown {
			keyed = append(keyed, f)
		}
	}
	src := tag.NewMetadata(keyed, nil)
	data, err := id3.Encode(t.Context(), src, id3.Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	got := parse(t, data)
	checkExtended(t, got)
	for key := tag.Composers; key <= tag.InitialKey; key++ {
		if !reflect.DeepEqual(src.Values(key), got.Values(key)) {
			t.Errorf("key %d: %q after, %q before", key, got.Values(key), src.Values(key))
		}
	}
	// The recording ID is a UFID frame and the performers one TMCL frame.
	for _, want := range []string{"UFID", "http://musicbrainz.org\x00" + mbRecording, "TMCL", "TDOR", "TCMP", "TSO2"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("tag lacks %q", want)
		}
	}
}

// A value that merely ends in parentheses keeps its text through a write.
func TestPerformerRoundTrip(t *testing.T) {
	values := []string{"Foo (band)", "A (b) (c)", "Plain", "Name ()"}
	src := tag.NewMetadata([]tag.SourceTag{{Key: tag.Performers, Values: values}}, nil)
	data, err := id3.Encode(t.Context(), src, id3.Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := parse(t, data).Performers(); !reflect.DeepEqual(got, values) {
		t.Errorf("Performers = %q, want %q", got, values)
	}
}
