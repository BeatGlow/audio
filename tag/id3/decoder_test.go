package id3_test

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/tag"
	_ "github.com/BeatGlow/audio/tag/id3"
)

func TestLeadingTagsSupplementPayloadMetadata(t *testing.T) {
	var waveBytes bytes.Buffer
	native := tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Artists, Values: []string{"Payload artist"}, Scope: tag.ScopeTrack},
	}, nil)
	encoder, err := audio.NewEncoder[int32](t.Context(), &waveBytes, wave.PCM{}, audio.Format{
		RateHz: 8000, Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}, audio.WithEncodeFrameCount(2), audio.WithEncodeMetadata(native))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encoder.WriteFrames(audio.Buffer[int32]{{3, -5}}); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}

	picture := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	data := bytes.Join([][]byte{
		id3Text("TPE1", "Leading artist"),
		id3Text("TALB", "Leading album"),
		id3Tag("APIC", append([]byte("\x03image/png\x00\x03cover\x00"), picture...)),
		waveBytes.Bytes(),
	}, nil)
	for _, tc := range []struct {
		name  string
		input io.Reader
	}{
		{"file", bytes.NewReader(data)},
		{"stream", bytes.NewBuffer(data)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoder, err := audio.NewDecoder[int32](t.Context(), tc.input)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if got := decoder.(audio.RegisteredFormatSource).RegisteredFormat(); got != "WAVE" {
				t.Fatalf("registered format = %q, want WAVE", got)
			}
			metadata := decoder.Metadata()
			if !slices.Equal(metadata.Artists(), []string{"Payload artist"}) || metadata.Album() != "Leading album" {
				t.Fatalf("artists = %v, album = %q", metadata.Artists(), metadata.Album())
			}
			if !slices.ContainsFunc(metadata.SourceTags(), func(field tag.SourceTag) bool {
				return field.Key == tag.Artists && slices.Contains(field.Values, "Leading artist")
			}) {
				t.Fatal("leading artist was lost from the source tags")
			}
			art := metadata.Artwork()
			if len(art) != 1 || art[0].Role != tag.ArtworkFront {
				t.Fatalf("artwork = %v", art)
			}
			image, err := art[0].Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = image.Close() }()
			if got, err := io.ReadAll(image); err != nil || !bytes.Equal(got, picture) {
				t.Fatalf("leading artwork = %x, %v", got, err)
			}
			block, err := decoder.NextBlock()
			if err != nil || len(block) != 1 || !slices.Equal(block[0], []int32{3, -5}) {
				t.Fatalf("decoded payload = %v, %v", block, err)
			}
		})
	}
}

func TestLeadingID3RejectsBrokenEnvelopes(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"truncated header", []byte("ID3\x04"), io.ErrUnexpectedEOF},
		{"truncated tag", id3Text("TIT2", "title")[:12], io.ErrUnexpectedEOF},
		{"invalid header", []byte("ID3\xff\x00\x00\x00\x00\x00\x00"), audio.ErrUnsupportedFormat},
		{"too many tags", bytes.Repeat(id3Text("TIT2", "title"), 9), audio.ErrUnsupportedFormat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, input := range []io.Reader{bytes.NewReader(tc.data), bytes.NewBuffer(tc.data)} {
				_, err := audio.NewDecoder[int32](t.Context(), input)
				if !errors.Is(err, tc.want) {
					t.Fatalf("open %T: %v, want %v", input, err, tc.want)
				}
			}
		})
	}
}

func id3Text(id, value string) []byte {
	return id3Tag(id, append([]byte{3}, value...))
}

func id3Tag(id string, data []byte) []byte {
	frame := append([]byte(id), 0, 0, 0, byte(len(data)), 0, 0)
	frame = append(frame, data...)
	return append([]byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, byte(len(frame))}, frame...)
}
