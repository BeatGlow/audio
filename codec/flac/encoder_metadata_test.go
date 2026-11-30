package flac_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"slices"
	"testing"

	mewkiz "github.com/mewkiz/flac"
	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/codec/flac"
	"github.com/BeatGlow/audio/tag"
)

func TestNativeRoundTripsVorbisCommentsAndArtwork(t *testing.T) {
	t.Parallel()
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	open := func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(pngData.Bytes())), nil
	}
	metadata := tag.NewMetadata([]tag.SourceTag{
		{Key: tag.Title, Values: []string{"Café à minuit"}},
		{Key: tag.Artists, Values: []string{"Lead", "Guest"}},
		{Key: tag.TrackCount, Values: []string{"12"}},
		{Namespace: "vorbis", Name: "COMMENT", Values: []string{"a=b", ""}},
	}, []tag.Artwork{
		tag.NewArtwork("image/png", tag.ArtworkFront, "Front", int64(pngData.Len()), open),
		tag.NewArtwork("image/png", tag.ArtworkBack, "Arrière", -1, open),
	})
	format := audio.Format{
		RateHz: 44100, Layout: audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	var output bytes.Buffer
	enc, err := audio.NewEncoder[int16](t.Context(), &output, flac.Native{}, format,
		audio.WithEncodeMetadata(metadata), audio.WithStrictEncodeMetadata())
	if err != nil {
		t.Fatal(err)
	}
	// Metadata is available immediately after open, even for a forward-only reader.
	dec, err := audio.NewDecoder[int16](t.Context(), bytes.NewBuffer(bytes.Clone(output.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	got := dec.Metadata()
	if err := dec.Close(); err != nil {
		t.Fatal(err)
	}
	if got.Title() != metadata.Title() || !slices.Equal(got.Artists(), metadata.Artists()) ||
		got.TrackCount() != metadata.TrackCount() {
		t.Fatalf("canonical metadata = %+v", got.SourceTags())
	}
	var comments []string
	for _, field := range got.SourceTags() {
		if field.Namespace == "vorbis" && field.Name == "COMMENT" {
			comments = append(comments, field.Values...)
		}
	}
	if !slices.Equal(comments, []string{"a=b", ""}) {
		t.Errorf("native comments = %q", comments)
	}
	artwork := got.Artwork()
	if len(artwork) != 2 {
		t.Fatalf("decoded %d pictures, want 2", len(artwork))
	}
	for i, want := range metadata.Artwork() {
		picture := artwork[i]
		if picture.MIMEType != want.MIMEType || picture.Role != want.Role ||
			picture.Description != want.Description || picture.Size != int64(pngData.Len()) {
			t.Errorf("picture %d descriptor = %+v, want %+v", i, picture, want)
		}
		r, err := picture.Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		data, readErr := io.ReadAll(r)
		if err := errors.Join(readErr, r.Close()); err != nil || !bytes.Equal(data, pngData.Bytes()) {
			t.Errorf("picture %d did not preserve its encoded PNG: %v", i, err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNativeStrictMetadataRejectsUnsupportedArtworkBeforeOpen(t *testing.T) {
	t.Parallel()
	openErr := errors.New("artwork must not be opened")
	open := func(context.Context) (io.ReadCloser, error) { return nil, openErr }
	metadata := tag.NewMetadata(nil, []tag.Artwork{
		tag.NewArtwork("image/png", tag.ArtworkFront, "", 1, open),
		tag.NewArtwork("application/octet-stream", tag.ArtworkOther, "", 1, open),
	})
	format := audio.Format{
		RateHz: 44100, Layout: audio.MonoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	var output bytes.Buffer
	_, err := audio.NewEncoder[int16](t.Context(), &output, flac.Native{}, format,
		audio.WithEncodeMetadata(metadata), audio.WithStrictEncodeMetadata())
	if !errors.Is(err, audio.ErrUnsupportedEncodeOption) || output.Len() != 0 {
		t.Fatalf("NewEncoder wrote %d bytes and returned %v", output.Len(), err)
	}
}

func TestNativePreservesNumberCommentsAndReadsTotals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, wantNumber      string
		number, explicitTotal [2]string
		readNumber            func(tag.Metadata) string
		readTotal             func(tag.Metadata) int
		wantTotal             int
	}{
		{
			name: "combined track number and total", number: [2]string{"TrackNumber", "03/12"},
			readNumber: tag.Metadata.TrackNumber, wantNumber: "3",
			readTotal: tag.Metadata.TrackCount, wantTotal: 12,
		},
		{
			name: "explicit track total takes precedence", number: [2]string{"TrackNumber", "03/12"},
			explicitTotal: [2]string{"TRACKTOTAL", "11"},
			readNumber:    tag.Metadata.TrackNumber, wantNumber: "3",
			readTotal: tag.Metadata.TrackCount, wantTotal: 11,
		},
		{
			name: "combined disc number and total", number: [2]string{"DISCNUMBER", "2/3"},
			readNumber: tag.Metadata.DiscNumber, wantNumber: "2",
			readTotal: tag.Metadata.DiscCount, wantTotal: 3,
		},
		{
			name: "explicit disc total takes precedence", number: [2]string{"DISCNUMBER", "2/3"},
			explicitTotal: [2]string{"DISCTOTAL", "4"},
			readNumber:    tag.Metadata.DiscNumber, wantNumber: "2",
			readTotal: tag.Metadata.DiscCount, wantTotal: 4,
		},
		{
			name: "alternative disc total tag takes precedence", number: [2]string{"DISCNUMBER", "2/3"},
			explicitTotal: [2]string{"TOTALDISCS", "5"},
			readNumber:    tag.Metadata.DiscNumber, wantNumber: "2",
			readTotal: tag.Metadata.DiscCount, wantTotal: 5,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			comment := &meta.VorbisComment{Vendor: "test", Tags: [][2]string{tc.number}}
			if tc.explicitTotal[0] != "" {
				comment.Tags = append(comment.Tags, tc.explicitTotal)
			}
			length := 8 + len(comment.Vendor)
			for _, field := range comment.Tags {
				length += 5 + len(field[0]) + len(field[1])
			}
			var input bytes.Buffer
			info := &meta.StreamInfo{BlockSizeMin: 4096, BlockSizeMax: 4096, SampleRate: 44100, NChannels: 1, BitsPerSample: 16}
			_, err := mewkiz.NewEncoder(&input, info, &meta.Block{
				Header: meta.Header{Type: meta.TypeVorbisComment, Length: int64(length)},
				Body:   comment,
			})
			if err != nil {
				t.Fatal(err)
			}
			checkTags := func(data []byte) tag.Metadata {
				t.Helper()
				reader := bytes.NewReader(data)
				tags, err := codec.ReadMetadata(t.Context(), reader, reader.Size())
				if err != nil {
					t.Fatal(err)
				}
				if number := tc.readNumber(tags); number != tc.wantNumber {
					t.Fatalf("number = %q, want %q", number, tc.wantNumber)
				}
				if total := tc.readTotal(tags); total != tc.wantTotal {
					t.Fatalf("total = %d, want %d", total, tc.wantTotal)
				}
				fields := tags.SourceTags()
				hasRawNumber := slices.ContainsFunc(fields, func(field tag.SourceTag) bool {
					return field.Name == tc.number[0] && slices.Equal(field.Values, []string{tc.number[1]})
				})
				if len(fields) != len(comment.Tags) || !hasRawNumber {
					t.Fatalf("source comments = %+v, want original %s=%q", fields, tc.number[0], tc.number[1])
				}
				return tags
			}
			parsed := checkTags(input.Bytes())
			format := audio.Format{
				RateHz: 44100, Layout: audio.MonoLayout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
			}
			var output bytes.Buffer
			enc, err := audio.NewEncoder[int16](t.Context(), &output, flac.Native{}, format,
				audio.WithEncodeMetadata(parsed), audio.WithStrictEncodeMetadata())
			if err != nil {
				t.Fatal(err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			checkTags(output.Bytes())
		})
	}
}
