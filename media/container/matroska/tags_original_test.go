package matroska

import (
	"testing"

	"github.com/BeatGlow/audio/tag"
)

// ebml encodes a two byte element ID with a one byte size (RFC 8794 sections
// 5 and 6).
func ebml(id uint16, data ...byte) []byte {
	return append([]byte{byte(id >> 8), byte(id), 0x80 | byte(len(data))}, data...)
}

// The Matroska tagging specification nests the tags of the original work
// under ORIGINAL, so ORIGINAL/DATE_RELEASED is the original date. A flat
// DATE_RELEASED stays the date.
func TestOriginalDateNested(t *testing.T) {
	inner := append(ebml(idTagName, []byte("DATE_RELEASED")...), ebml(idTagString, []byte("1979")...)...)
	outer := append(ebml(idTagName, []byte("ORIGINAL")...), ebml(idSimpleTag, inner...)...)
	var texts []tag.SourceTag
	if err := parseSimpleTag(outer, tag.ScopeAlbum, targetAlbum, "", 0, &tagBudget{}, &texts); err != nil {
		t.Fatal(err)
	}
	if err := parseSimpleTag(inner, tag.ScopeAlbum, targetAlbum, "", 0, &tagBudget{}, &texts); err != nil {
		t.Fatal(err)
	}
	m := tag.NewMetadata(texts, nil)
	if got := m.OriginalDate(); got != "1979" {
		t.Errorf("OriginalDate = %q, want 1979", got)
	}
	if got := m.First(tag.Date); got != "1979" {
		t.Errorf("Date = %q from the flat DATE_RELEASED", got)
	}
	if n := len(m.Values(tag.OriginalDate)); n != 1 {
		t.Errorf("%d original dates, want 1", n)
	}
}
