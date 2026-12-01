package bitstream

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dolby/header"
	"github.com/BeatGlow/audio/codec/matroska/ebml"
	"github.com/BeatGlow/audio/internal/dts"
)

func TestOpenMatroskaUsesPlayableTrackWhenDefaultCodecFails(t *testing.T) {
	ac3 := matroskaFallbackFixture(t, "../../../internal/dolby/testdata/tones-5.1.ac3")
	dtsPacket := matroskaFallbackFixture(t, "../../../internal/dts/testdata/xll-51.dts")[:68]
	dtsPacket[57] ^= 1 // Invalid XLL navigation CRC in the lead-in packet.
	badAC3 := bytes.Clone(ac3[:len(ac3)/2])
	badAC3[len(badAC3)-1] ^= 1 // The header opens, but decoding fails the CRC.
	defaultTrack := func(codecID string) []byte { return matroskaPacketTestTrack(1, 2, codecID, nil) }
	alternate := matroskaPacketTestTrack(2, 2, ebml.CodecAC3, []byte{0x88, 0x81, 0})
	first := matroskaFallbackBlock(2, ac3[:len(ac3)/2])
	second := matroskaFallbackBlock(2, ac3[len(ac3)/2:])
	baseline, _, err := openTestTrack(t, matroskaPacketTestFile(alternate, first, second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = baseline.Close() })
	wantFormat := baseline.PCMFormat()
	want := make([][]float32, len(wantFormat.Layout))
	for range 2 {
		block, err := baseline.NextBlock()
		if err != nil || blockFrames(block) != 1536 {
			t.Fatalf("baseline AC-3 block = %d samples, %v", blockFrames(block), err)
		}
		for ch, plane := range planesAs[float32](block) {
			want[ch] = append(want[ch], plane...)
		}
	}
	if wantFormat.RateHz != 48000 || len(want) != 6 || !slices.ContainsFunc(want[0], func(sample float32) bool { return sample != 0 }) {
		t.Fatalf("baseline must contain audible 48 kHz 5.1 PCM, got %+v", wantFormat)
	}

	for _, tc := range []struct {
		name   string
		tracks []byte
		blocks [][]byte
	}{
		{
			"default DTS before AC-3",
			bytes.Join([][]byte{defaultTrack(ebml.CodecDTS), alternate}, nil),
			[][]byte{matroskaFallbackBlock(1, dtsPacket), first, second},
		},
		{
			"default DTS after AC-3",
			bytes.Join([][]byte{alternate, defaultTrack(ebml.CodecDTS)}, nil),
			[][]byte{first, matroskaFallbackBlock(1, dtsPacket), second},
		},
		{
			"default AC-3 fails after opening its header",
			bytes.Join([][]byte{defaultTrack(ebml.CodecAC3), alternate}, nil),
			[][]byte{matroskaFallbackBlock(1, badAC3), first, second},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := matroskaPacketTestFile(tc.tracks, tc.blocks...)
			decoder, format, err := openTestTrack(t, file)
			if err != nil {
				t.Fatal(err)
			}
			if format != "Matroska/AC3" {
				t.Fatalf("selected codec = %q, want Matroska/AC3", format)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if got := decoder.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", got, wantFormat)
			}
			for i := range 2 {
				block, err := decoder.NextBlock()
				if err != nil || blockFrames(block) != 1536 {
					t.Fatalf("block %d = %d samples, %v", i, blockFrames(block), err)
				}
				for ch, plane := range planesAs[float32](block) {
					if !slices.Equal(plane, want[ch][i*1536:(i+1)*1536]) {
						t.Fatalf("block %d channel %d differs from the AC-3-only file", i, ch)
					}
				}
			}
			if _, err := decoder.NextBlock(); err != io.EOF {
				t.Fatalf("end of alternate track = %v, want EOF", err)
			}
		})
	}
}

func TestOpenMatroskaDoesNotHideDemuxOrMidstreamErrors(t *testing.T) {
	registerMatroskaForTest()
	ac3 := matroskaFallbackFixture(t, "../../../internal/dolby/testdata/tones-5.1.ac3")
	goodDTS := matroskaFallbackFixture(t, "../../../internal/dts/testdata/xll-51.dts")[:68]
	badDTS := bytes.Clone(goodDTS)
	badDTS[57] ^= 1
	badAC3 := bytes.Clone(ac3)
	badAC3[len(badAC3)-1] ^= 1
	tracks := bytes.Join([][]byte{
		matroskaPacketTestTrack(2, 2, ebml.CodecAC3, []byte{0x88, 0x81, 0}),
		matroskaPacketTestTrack(1, 2, ebml.CodecDTS, nil),
	}, nil)
	for _, tc := range []struct {
		name   string
		blocks [][]byte
		open   bool
		want   error
	}{
		{
			"all codec initializations fail",
			[][]byte{matroskaFallbackBlock(1, badDTS), matroskaFallbackBlock(2, badAC3)},
			false,
			dts.ErrInvalid,
		},
		{
			"default packet exceeds the demux read limit",
			[][]byte{matroskaFallbackBlock(1, make([]byte, ebml.MaxPacket+1)), matroskaFallbackBlock(2, ac3)},
			false,
			ebml.ErrReadLimit,
		},
		{
			"selected default codec fails after opening",
			[][]byte{matroskaFallbackBlock(2, ac3), matroskaFallbackBlock(1, goodDTS), matroskaFallbackBlock(1, badDTS)},
			true,
			dts.ErrInvalid,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := matroskaPacketTestFile(tracks, tc.blocks...)
			decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(file))
			if !tc.open {
				if decoder != nil || !errors.Is(err, tc.want) || errors.Is(err, header.ErrFormat) ||
					!strings.HasPrefix(err.Error(), "codec: open Matroska/DTS: ") {
					t.Fatalf("open returned %v, want %v with no decoder", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if block, err := decoder.NextBlock(); err != nil || block.Frames() != 1024 || len(block) != 6 {
				t.Fatalf(
					"expected default DTS PCM, got %d frames, %d integer planes, %v",
					block.Frames(),
					len(planesAs[int32](block)),
					err,
				)
			}
			if block, err := decoder.NextBlock(); block.Frames() != 0 || !errors.Is(err, tc.want) ||
				!strings.HasPrefix(err.Error(), "codec: decode Matroska/DTS: ") {
				t.Fatalf(
					"after the default track failed got %d samples, %v, want %v",
					block.Frames(),
					err,
					tc.want,
				)
			}
		})
	}
}

func matroskaFallbackFixture(t *testing.T, filename string) []byte {
	t.Helper()
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func matroskaFallbackBlock(track byte, packet []byte) []byte {
	return matroskaPacketTestElement(0xa3, append([]byte{0x80 | track, 0, 0, 0x80}, packet...))
}

func openTestTrack(t testing.TB, data []byte) (*TrackDecoder, string, error) {
	t.Helper()
	r := bytes.NewReader(data)
	return OpenTrack(t.Context(), io.NewSectionReader(r, 0, r.Size()), r, 0)
}
