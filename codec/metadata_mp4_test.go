package codec_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/tag"
)

func TestMP4MetadataKeepsTrackPriorityAndOpensCoverOnlyOnDemand(t *testing.T) {
	samples, err := os.ReadFile("../testdata/aac-lc-51.m4a")
	if err != nil {
		t.Fatal(err)
	}
	image := []byte{0x89, 'P', 'N', 'G', 13, 10, 26, 10, 0, 1, 2, 3}
	movieTags := mp4TestMeta(slices.Concat(
		mp4TestAtom("\xa9nam", mp4TestValue(1, 0, []byte("File title"))),
		mp4TestAtom(
			"\xa9ART",
			slices.Concat(mp4TestValue(1, 0, []byte("Artist 1")), mp4TestValue(1, 0, []byte("Artist 2"))),
		),
		mp4TestAtom("\xa9gen", mp4TestValue(1, 0, []byte("Electronic"))),
		mp4TestAtom("gnre", mp4TestValue(0, 0, []byte{0, 18})),
		mp4TestAtom("\xa9day", mp4TestValue(1, 0, []byte("2025-04-18"))),
		mp4TestAtom("trkn", mp4TestValue(0, 0, []byte{0, 0, 0, 9, 0, 12, 0, 0})),
		mp4TestAtom("disk", mp4TestValue(0, 0, []byte{0, 0, 0, 2, 0, 3})),
		mp4TestAtom("covr", mp4TestValue(14, 0, image)),
		mp4TestAtom("----", slices.Concat(
			mp4TestAtom("data", mp4TestValueBody(1, 7, []byte("session-12"))),
			mp4TestAtom("name", append(make([]byte, 4), "Session"...)),
			mp4TestAtom("mean", append(make([]byte, 4), "org.example"...)),
		)),
	))
	keys := binary.BigEndian.AppendUint32(make([]byte, 4), 1)
	keys = append(keys, mp4TestAtom("mdta", []byte("com.apple.quicktime.album"))...)
	keyed := mp4TestAtom("meta", slices.Concat(
		make([]byte, 4),
		mp4TestAtom("ilst", mp4TestAtom("\x00\x00\x00\x01", mp4TestValue(1, 0, []byte("Keyed album")))),
		mp4TestAtom("keys", keys),
	))
	trackTags := mp4TestMeta(mp4TestAtom("\xa9nam", mp4TestValue(1, 0, []byte("Selected track title"))))
	data := mp4TestWithMetadata(samples, trackTags, append(movieTags, keyed...))
	imageOffset := bytes.Index(data, image)
	if imageOffset < 0 {
		t.Fatal("artwork fixture missing")
	}
	source := &artworkReadCounter{
		Reader: bytes.NewReader(data),
		start:  int64(imageOffset),
		end:    int64(imageOffset + len(image)),
	}
	metadata, err := codec.ReadMetadata(t.Context(), source, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Title() != "Selected track title" || metadata.Album() != "Keyed album" ||
		!slices.Equal(metadata.Artists(), []string{"Artist 1", "Artist 2"}) {
		t.Fatalf("metadata = %+v", metadata.SourceTags())
	}
	if !slices.Equal(metadata.Genres(), []string{"Electronic", "Rock"}) || metadata.Date() != "2025-04-18" ||
		metadata.TrackNumber() != "9" || metadata.DiscNumber() != "2" {
		t.Fatalf("release metadata = %+v", metadata.SourceTags())
	}
	foundNative := false
	for _, field := range metadata.SourceTags() {
		if field.Namespace == "org.example" && field.Name == "Session" && field.Locale == 7 &&
			slices.Equal(field.Values, []string{"session-12"}) {
			foundNative = true
		}
	}
	if !foundNative {
		t.Fatalf("missing freeform field: %+v", metadata.SourceTags())
	}
	artwork := metadata.Artwork()
	if source.reads != 0 || len(artwork) != 1 || artwork[0].MIMEType != "image/png" || artwork[0].Role != audio.ArtworkFront {
		t.Fatalf("artwork = %+v after %d image reads", artwork, source.reads)
	}
	reader, err := artwork[0].Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	got, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(got, image) {
		t.Fatalf("artwork bytes = %x, err %v", got, err)
	}
	decoder, err := audio.NewDecoderContext[float32](t.Context(), bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decoder.Close() }()
	block, err := decoder.NextBlock()
	if err != nil || block.Frames() == 0 || decoder.Metadata().Title() != metadata.First(tag.Title) {
		t.Fatalf(
			"AAC playback returned %d frames, title %q and error %v",
			block.Frames(),
			decoder.Metadata().Title(),
			err,
		)
	}
}

type artworkReadCounter struct {
	*bytes.Reader
	start, end int64
	reads      int
}

func (r *artworkReadCounter) ReadAt(p []byte, off int64) (int, error) {
	if len(p) > 0 && off < r.end && off+int64(len(p)) > r.start {
		r.reads++
	}
	return r.Reader.ReadAt(p, off)
}

func mp4TestAtom(name string, body []byte) []byte {
	head := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	head = append(head, name...)
	return append(head, body...)
}

func mp4TestMeta(items []byte) []byte {
	return mp4TestAtom("meta", append(make([]byte, 4), mp4TestAtom("ilst", items)...))
}

func mp4TestValue(kind, locale uint32, value []byte) []byte {
	return mp4TestAtom("data", mp4TestValueBody(kind, locale, value))
}

func mp4TestValueBody(kind, locale uint32, value []byte) []byte {
	return append(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, kind), locale), value...)
}

func mp4TestWithMetadata(original, trackTags, movieTags []byte) []byte {
	// Move the expanded movie box behind the media data. Replacing the
	// original movie with equally long padding keeps sample offsets valid.
	result := bytes.Clone(original)
	for pos := 0; pos+8 <= len(original); {
		size := int(binary.BigEndian.Uint32(original[pos:]))
		if size < 8 || size > len(original)-pos {
			break
		}
		if string(original[pos+4:pos+8]) == "moov" {
			copy(result[pos+4:pos+8], "free")
			movie := original[pos+8 : pos+size]
			var updated []byte
			for len(movie) >= 8 {
				length := int(binary.BigEndian.Uint32(movie))
				child := movie[:length]
				if string(child[4:8]) == "trak" {
					child = mp4TestAtom("trak", append(bytes.Clone(child[8:]), trackTags...))
				}
				updated = append(updated, child...)
				movie = movie[length:]
			}
			// A second unrelated track's metadata must not affect playback.
			ignored := mp4TestMeta(mp4TestAtom("\xa9nam", mp4TestValue(1, 0, []byte("Unselected title"))))
			updated = append(updated, mp4TestAtom("trak", ignored)...)
			updated = append(updated, movieTags...)
			return append(result, mp4TestAtom("moov", updated)...)
		}
		pos += size
	}
	return result
}
