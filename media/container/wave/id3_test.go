package wave_test

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// The test package imports only the WAVE container, so the leading tag is
// handled by the container id3 that wave imports itself.

func id3Frames(title string, padding int) []byte {
	frame := append([]byte("TIT2"), 0, 0, 0, byte(len(title)+1), 0, 0, 3)
	frame = append(frame, title...)
	frame = append(frame, make([]byte, padding)...)
	size := len(frame)
	head := []byte("ID3\x04\x00\x00")
	head = append(head, byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f))
	return append(head, frame...)
}

func TestLeadingID3TagWithOnlyWaveImported(t *testing.T) {
	titlesOf := func(m tag.Metadata) (titles []string) {
		for _, f := range m.SourceTags() {
			if f.Key == tag.Title && f.Namespace == "id3" {
				titles = append(titles, f.Values...)
			}
		}
		return titles
	}
	byName := map[string][]byte{}
	for _, f := range handFixtures() {
		byName[f.name] = f.data
	}
	for _, fixture := range []string{"s16-stereo-tags", "f32-stereo", "long-s16-stereo", "rf64"} {
		plain := byName[fixture]
		for _, tc := range []struct {
			name   string
			lead   []byte
			titles []string
		}{
			{"one tag", id3Frames("One", 0), []string{"One"}},
			{"stacked tags", slices.Concat(id3Frames("First", 0), id3Frames("Second", 0), id3Frames("Third", 0)), []string{"First", "Second", "Third"}},
			{"tag with its own padding", id3Frames("Padded", 300), []string{"Padded"}},
		} {
			for _, forward := range []bool{false, true} {
				name := fixture + "/" + tc.name + "/random"
				if forward {
					name = fixture + "/" + tc.name + "/forward"
				}
				t.Run(name, func(t *testing.T) {
					data := slices.Concat(tc.lead, plain)
					in := func(b []byte) io.Reader {
						if forward {
							return onlyReader{bytes.NewReader(b)}
						}
						return bytes.NewReader(b)
					}
					want, err := openNew[int32](t.Context(), in(plain))
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = want.Close() }()
					got, err := media.NewReader[int32](t.Context(), in(data))
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = got.Close() }()
					if !got.PCMFormat().Equal(want.PCMFormat()) {
						t.Errorf("format %+v, want %+v", got.PCMFormat(), want.PCMFormat())
					}
					// The payload's tags come first, then the leading ones.
					if titles, wantTitles := titlesOf(got.Metadata()), slices.Concat(titlesOf(want.Metadata()), tc.titles); !slices.Equal(titles, wantTitles) {
						t.Errorf("titles %v, want %v", titles, wantTitles)
					}
					a, aErr := drain(want, len(want.PCMFormat().Layout))
					b, bErr := drain[int32](got, len(got.PCMFormat().Layout))
					if endClass(aErr) != endClass(bErr) || !sameBlocks(a, b) {
						t.Errorf("PCM differs: %d frames, want %d (%v, %v)", len(b[0]), len(a[0]), bErr, aErr)
					}
				})
			}
		}
	}
}
