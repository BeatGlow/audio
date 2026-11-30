package matroska_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/matroska"
	"github.com/BeatGlow/audio/tag"
)

func TestPCMStrictMetadataRejectsUnwritableTotalsBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field tag.SourceTag
	}{
		{
			name: "track total in ID3 position",
			field: tag.SourceTag{
				Key: tag.TrackNumber, Namespace: "id3", Name: "TRCK",
				Values: []string{"3/12"}, Normalized: []string{"3"},
			},
		},
		{
			name: "disc total in Vorbis position",
			field: tag.SourceTag{
				Key: tag.DiscNumber, Namespace: "vorbis", Name: "DISCNUMBER", Values: []string{"1/2"},
			},
		},
		{
			name: "explicit total",
			field: tag.SourceTag{
				Key: tag.TrackCount, Namespace: "vorbis", Name: "TRACKTOTAL", Values: []string{"12"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			metadata := tag.NewMetadata([]tag.SourceTag{tc.field}, nil)
			enc, err := audio.NewEncoder[int16](t.Context(), &out, matroska.PCM{}, matroskaMetadataPCMFormat(),
				audio.WithEncodeMetadata(metadata), audio.WithStrictEncodeMetadata())
			if enc != nil {
				t.Cleanup(func() { _ = enc.Abort() })
			}
			if !errors.Is(err, audio.ErrUnsupportedEncodeOption) || out.Len() != 0 {
				t.Fatalf("strict open error = %v, wrote %d bytes, want unsupported option before output", err, out.Len())
			}
		})
	}
}

func TestPCMMetadataKeepsRepresentablePositions(t *testing.T) {
	for _, tc := range []struct {
		name          string
		strict        bool
		trackPosition string
		discPosition  string
	}{
		{name: "strict with empty unsupported fields", strict: true, trackPosition: "3", discPosition: "1"},
		{name: "best effort with totals", trackPosition: "3/12", discPosition: "1/2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			metadata := tag.NewMetadata([]tag.SourceTag{
				{Key: tag.TrackNumber, Namespace: "id3", Name: "TRCK", Values: []string{tc.trackPosition}},
				{Key: tag.DiscNumber, Namespace: "id3", Name: "TPOS", Values: []string{tc.discPosition}},
				{Key: tag.Station, Values: []string{""}},
				{Namespace: "id3", Name: "TXXX", Values: []string{""}},
			}, nil)
			options := []audio.EncodeOption{audio.WithEncodeMetadata(metadata)}
			if tc.strict {
				options = append(options, audio.WithStrictEncodeMetadata())
			}
			enc, err := audio.NewEncoder[int16](t.Context(), &out, matroska.PCM{}, matroskaMetadataPCMFormat(), options...)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = enc.Abort() })
			if _, err := enc.WriteFrames(audio.Buffer[int16]{{1, 2}}); err != nil {
				t.Fatal(err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}

			dec, err := audio.NewDecoder[int16](t.Context(), bytes.NewReader(out.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			got := dec.Metadata()
			if got.TrackNumber() != "3" || got.DiscNumber() != "1" || got.TrackCount() != 0 || got.DiscCount() != 0 {
				t.Fatalf("decoded track %s/%d and disc %s/%d, want positions 3 and 1 without totals",
					got.TrackNumber(), got.TrackCount(), got.DiscNumber(), got.DiscCount())
			}
		})
	}
}

func matroskaMetadataPCMFormat() audio.Format {
	return audio.Format{
		RateHz: 48000, Layout: audio.LayoutFromMask(1, 0),
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
}
