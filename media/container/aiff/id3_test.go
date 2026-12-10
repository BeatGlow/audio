package aiff_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/aiff"
	"github.com/BeatGlow/audio/tag"
)

// The test package imports no ID3 package. A leading tag works because aiff
// imports the container id3 itself.

func leadingTag(title string, padding int) []byte {
	frame := append([]byte("TIT2"), 0, 0, 0, byte(len(title)+1), 0, 0, 3)
	frame = append(frame, title...)
	frame = append(frame, make([]byte, padding)...)
	size := len(frame)
	head := []byte("ID3\x04\x00\x00")
	head = append(head, byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f))
	return append(head, frame...)
}

func TestLeadingID3TagWithOnlyAIFFImported(t *testing.T) {
	format := audio.Format{
		RateHz: 44100, Layout: audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	pcm := signal[int32](format, 6000)
	var plain memFile
	own := tag.NewMetadata([]tag.SourceTag{{Key: tag.Artists, Values: []string{"Payload artist"}, Scope: tag.ScopeTrack}}, nil)
	if err := newEncode(t.Context(), &plain, aiff.Container{}, "pcm-s16be", format, pcm, media.WithMetadata(own)); err != nil {
		t.Fatal(err)
	}
	read := func(t *testing.T, data []byte) (audio.Buffer[int32], tag.Metadata) {
		r, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		return drain[int32](t, r, 700), r.Metadata()
	}
	wantPCM, wantMeta := read(t, plain.buf)
	if !equalBuffers(wantPCM, pcm) {
		t.Fatal("the untagged file does not read back")
	}

	for _, tc := range []struct {
		name   string
		lead   []byte
		titles []string
	}{
		{"one tag", leadingTag("One", 0), []string{"One"}},
		{"stacked tags", slices.Concat(leadingTag("First", 0), leadingTag("Second", 0)), []string{"First", "Second"}},
		{"tag with padding", leadingTag("Padded", 400), []string{"Padded"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, meta := read(t, slices.Concat(tc.lead, plain.buf))
			if !equalBuffers(got, wantPCM) {
				t.Error("PCM differs from the untagged file")
			}
			if !slices.Equal(meta.Artists(), wantMeta.Artists()) {
				t.Errorf("artists %v, want the payload's %v", meta.Artists(), wantMeta.Artists())
			}
			var titles []string
			for _, f := range meta.SourceTags() {
				if f.Key == tag.Title && f.Namespace == "id3" {
					titles = append(titles, f.Values...)
				}
			}
			if !slices.Equal(titles, tc.titles) {
				t.Errorf("titles %v, want %v", titles, tc.titles)
			}
		})
	}

	t.Run("forward only", func(t *testing.T) {
		data := slices.Concat(leadingTag("One", 0), plain.buf)
		_, err := media.NewReader[int32](t.Context(), onlyReaderOf(data))
		if !errors.Is(err, media.ErrSeekRequired) {
			t.Fatalf("forward-only input: %v, want ErrSeekRequired", err)
		}
	})
}

type forwardOnly struct{ r *bytes.Reader }

func (f forwardOnly) Read(p []byte) (int, error) { return f.r.Read(p) }

func onlyReaderOf(data []byte) forwardOnly { return forwardOnly{bytes.NewReader(data)} }
