package id3_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

func TestReadTagsLeavesID3CoverBytesUnreadUntilOpen(t *testing.T) {
	image := []byte{0xff, 0xd8, 0xff, 0xe1, 0xff, 0x00, 0xff, 0xd9}
	for _, tc := range []struct {
		name                          string
		version, tagFlags, frameFlags byte
		pictureHeader                 []byte
		textName                      string
		unsync                        bool
		size                          int64
	}{
		{
			"ID3v2.2 PIC",
			2,
			0,
			0,
			[]byte("\x00JPG\x03Front\x00"),
			"TT2",
			false,
			int64(len(image)),
		},
		{
			"ID3v2.3 APIC",
			3,
			0,
			0,
			[]byte("\x00image/jpeg\x00\x03\x00"),
			"TIT2",
			false,
			int64(len(image)),
		},
		{
			"ID3v2.4 APIC UTF-16",
			4,
			0,
			0,
			[]byte("\x02image/jpeg\x00\x03\x00F\x00r\x00o\x00n\x00t\x00\x00"),
			"TIT2",
			false,
			int64(len(image)),
		},
		{
			"ID3v2.4 frame unsynchronization",
			4,
			0,
			2,
			[]byte("\x00image/jpeg\x00\x03Front\x00"),
			"TIT2",
			true,
			-1,
		},
		{
			"ID3v2.4 frame with a data length indicator",
			4,
			0,
			3,
			[]byte("\x00image/jpeg\x00\x03Front\x00"),
			"TIT2",
			true,
			int64(len(image)),
		},
		{
			"ID3v2.3 tag unsynchronization",
			3,
			0x80,
			0,
			[]byte("\x00image/jpeg\x00\x03Front\x00"),
			"TIT2",
			true,
			int64(len(image)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pictureHeader := tc.pictureHeader
			storedImage := image
			if tc.unsync {
				storedImage = []byte{0xff, 0xd8, 0xff, 0x00, 0xe1, 0xff, 0x00, 0x00, 0xff, 0xd9}
			}
			title := []byte("\x00Recording")
			var fields []byte
			if tc.version == 2 {
				fields = append([]byte(tc.textName), 0, 0, byte(len(title)))
			} else {
				fields = append([]byte(tc.textName), 0, 0, 0, byte(len(title)), 0, 0)
			}
			fields = append(fields, title...)
			if tc.frameFlags&1 != 0 {
				pictureHeader = append([]byte{0, 0, 0, byte(len(pictureHeader) + len(image))}, pictureHeader...)
			}
			frameSize := len(pictureHeader) + len(storedImage)
			if tc.tagFlags != 0 {
				frameSize = len(pictureHeader) + len(image)
			}
			if tc.version == 2 {
				fields = append(fields, 'P', 'I', 'C', 0, 0, byte(frameSize))
			} else {
				fields = append(fields, 'A', 'P', 'I', 'C', 0, 0, 0, byte(frameSize), 0, tc.frameFlags)
			}
			fields = append(fields, pictureHeader...)
			start := int64(10 + len(fields))
			fields = append(fields, storedImage...)
			album := []byte("\x00Album")
			if tc.version == 2 {
				fields = append(fields, 'T', 'A', 'L', 0, 0, byte(len(album)))
			} else {
				fields = append(fields, 'T', 'A', 'L', 'B', 0, 0, 0, byte(len(album)), 0, 0)
			}
			fields = append(fields, album...)
			data := append([]byte{'I', 'D', '3', tc.version, 0, tc.tagFlags, 0, 0, 0, byte(len(fields))}, fields...)
			source := &id3DeferredCoverSource{
				Reader: bytes.NewReader(data),
				start:  start,
				end:    start + int64(len(storedImage)),
			}
			result, err := tagdata.ReadID3Tags(tagdata.WithReadContext(t.Context(), io.NewSectionReader(source, 0, int64(len(data)))), int64(len(data)))
			if err != nil {
				t.Fatalf("ReadTags failed before cover bytes were available: %v", err)
			}
			got := result.Metadata()
			wantAlbum := "Album"
			if tc.tagFlags != 0 {
				wantAlbum = ""
			}
			if got.Album() != wantAlbum {
				t.Fatalf("album after the picture = %q, want %q", got.Album(), wantAlbum)
			}
			art := got.Artwork()
			if got.Title() != "Recording" || len(art) != 1 {
				t.Fatalf("title %q, artwork %v", got.Title(), art)
			}
			if art[0].MIMEType != "image/jpeg" || art[0].Role != tag.ArtworkFront || art[0].Size != tc.size {
				t.Fatalf("artwork descriptor = %+v", art[0])
			}
			cover, err := art[0].Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			source.ready = true
			payload, err := io.ReadAll(cover)
			if err := errors.Join(err, cover.Close()); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(payload, image) {
				t.Fatalf("opened cover = %x, want %x", payload, image)
			}
		})
	}
}

type id3DeferredCoverSource struct {
	*bytes.Reader
	start, end int64
	ready      bool
}

func (r *id3DeferredCoverSource) ReadAt(dst []byte, offset int64) (int, error) {
	if !r.ready && len(dst) > 0 && offset < r.end && offset+int64(len(dst)) > r.start {
		return 0, errors.New("cover payload is unavailable")
	}
	return r.Reader.ReadAt(dst, offset)
}
