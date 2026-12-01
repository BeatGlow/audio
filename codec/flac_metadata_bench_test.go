package codec_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/codec/ogg"
)

const flacMetadataTitle = "FLAC metadata"

func BenchmarkFLACMetadataRead(b *testing.B) {
	for _, container := range []struct {
		name string
		ogg  bool
	}{
		{name: "native"},
		{name: "ogg", ogg: true},
	} {
		for _, illustrated := range []bool{false, true} {
			name := container.name + "/title"
			if illustrated {
				name = container.name + "/tags-cover-padding"
			}
			b.Run(name, func(b *testing.B) {
				data, _ := flacMetadataFixture(b, container.ogg, illustrated)
				b.Run("tags", func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						meta, err := codec.ReadMetadata(b.Context(), bytes.NewReader(data), int64(len(data)))
						if err != nil || meta.Title() != flacMetadataTitle {
							b.Fatalf("title = %q, error = %v", meta.Title(), err)
						}
					}
				})
				b.Run("stream-open", func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						dec, err := audio.NewDecoder[int32](b.Context(), bytes.NewBuffer(data))
						if err != nil {
							b.Fatal(err)
						}
						if got := dec.Metadata().Title(); got != flacMetadataTitle {
							b.Fatalf("title = %q", got)
						}
						if err := dec.Close(); err != nil {
							b.Fatal(err)
						}
					}
				})
			})
		}
	}
}

// A continued Ogg picture packet must remain readable after later header pages
// have replaced the packet buffer.
func TestFLACMetadataKeepsArtworkAcrossSubsequentBlocks(t *testing.T) {
	for _, container := range []struct {
		name string
		ogg  bool
	}{
		{name: "native"},
		{name: "ogg", ogg: true},
	} {
		t.Run(container.name, func(t *testing.T) {
			data, want := flacMetadataFixture(t, container.ogg, true)
			dec, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dec.Close() }()
			art := dec.Metadata().Artwork()
			if len(art) != 1 || art[0].Description != "Front" {
				t.Fatalf("decoded artwork = %+v, want one cover labeled Front", art)
			}
			r, err := art[0].Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			got, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("read %d cover bytes, error %v, want %d original bytes", len(got), err, len(want))
			}
		})
	}
}

// Construct RFC 9639 metadata independently of the encoders so both revisions
// see identical blocks. The picture payload is opaque to the metadata reader.
func flacMetadataFixture(t testing.TB, inOgg, illustrated bool) (data, art []byte) {
	t.Helper()
	le, be := binary.LittleEndian, binary.BigEndian
	prefix := []byte("fLaC\x00\x00\x00\x22")
	streamInfo := make([]byte, 34)
	be.PutUint16(streamInfo, 4096)
	be.PutUint16(streamInfo[2:], 4096)
	be.PutUint64(streamInfo[10:], 48000<<44|15<<36)
	prefix = append(prefix, streamInfo...)
	fields := []string{"TITLE=" + flacMetadataTitle}
	if illustrated {
		for i := range 256 {
			fields = append(fields, fmt.Sprintf("EXTRA%d=%s", i, strings.Repeat("x", 72)))
		}
	}
	comments := le.AppendUint32(nil, 7)
	comments = append(comments, "fixture"...)
	comments = le.AppendUint32(comments, uint32(len(fields)))
	for _, field := range fields {
		comments = le.AppendUint32(comments, uint32(len(field)))
		comments = append(comments, field...)
	}
	blocks := [][]byte{makeFLACMetadataBlock(4, comments)}
	if illustrated {
		art = bytes.Repeat([]byte{0xff, 0xd8, 0x13, 0x37}, 32<<10)
		picture := be.AppendUint32(nil, 3)
		picture = be.AppendUint32(picture, uint32(len("image/jpeg")))
		picture = append(picture, "image/jpeg"...)
		picture = be.AppendUint32(picture, uint32(len("Front")))
		picture = append(picture, "Front"...)
		for _, field := range []uint32{1, 1, 24, 0, uint32(len(art))} {
			picture = be.AppendUint32(picture, field)
		}
		picture = append(picture, art...)
		blocks = append(blocks, makeFLACMetadataBlock(6, picture), makeFLACMetadataBlock(1, make([]byte, 512<<10)))
	}
	blocks[len(blocks)-1][0] |= 0x80
	if !inOgg {
		for _, block := range blocks {
			prefix = append(prefix, block...)
		}
		return prefix, art
	}
	var out bytes.Buffer
	writer := ogg.NewWriter(&out)
	first := be.AppendUint16([]byte("\x7fFLAC\x01\x00"), uint16(len(blocks)))
	if err := writer.WriteHeaderPacket(append(first, prefix...)); err != nil {
		t.Fatal(err)
	}
	for _, block := range blocks {
		if err := writer.WriteHeaderPacket(block); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Finish(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), art
}

func makeFLACMetadataBlock(kind byte, body []byte) []byte {
	size := len(body)
	return append([]byte{kind, byte(size >> 16), byte(size >> 8), byte(size)}, body...)
}
