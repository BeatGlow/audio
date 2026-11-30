package matroska_test

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/matroska"
)

func TestPCMOnAForwardOnlyWriterPreservesSampleWords(t *testing.T) {
	t.Run("unsigned 8-bit", func(t *testing.T) {
		roundTripPCM(t, matroska.PCM{}, audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8},
			audio.Buffer[uint8]{{0, 128, 255}})
	})
	t.Run("signed 16-bit little endian", func(t *testing.T) {
		roundTripPCM(t, matroska.PCM{}, audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
			audio.Buffer[int16]{{-32768, 0, 32767}, {0x1234, -1, 0x3412}})
	})
	t.Run("signed 24-bit big endian", func(t *testing.T) {
		roundTripPCM(t, matroska.PCM{BigEndian: true}, audio.Encoding{Kind: audio.SignedPCM, Bits: 24},
			audio.Buffer[int32]{{-8388608, 0, 8388607}, {0x123456, -1, 0x654321}})
	})
	t.Run("signed 32-bit little endian", func(t *testing.T) {
		roundTripPCM(t, matroska.PCM{}, audio.Encoding{Kind: audio.SignedPCM, Bits: 32},
			audio.Buffer[int32]{{-2147483648, 0, 2147483647}})
	})
	t.Run("32-bit IEEE float", func(t *testing.T) {
		roundTripPCM(t, matroska.PCM{}, audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			audio.Buffer[float32]{{-0.37261, 0, 0.59231}})
	})
	t.Run("64-bit IEEE float", func(t *testing.T) {
		roundTripPCM(t, matroska.PCM{}, audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
			audio.Buffer[float64]{{-0.372613245861, 0, 0.592314378651}})
	})
	t.Run("empty stream", func(t *testing.T) {
		roundTripPCM(t, matroska.PCM{}, audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
			audio.Buffer[int16]{{}})
	})
}

func roundTripPCM[T audio.Sample](t *testing.T, spec matroska.PCM, encoding audio.Encoding, want audio.Buffer[T]) {
	t.Helper()
	format := audio.Format{
		RateHz: 44100, Layout: audio.LayoutFromMask(len(want), 0), Encoding: encoding,
	}
	var out bytes.Buffer
	encoder, err := audio.NewEncoder[T](t.Context(), &out, spec, format)
	if err != nil {
		t.Fatal(err)
	}
	if want.Frames() != 0 {
		if n, err := encoder.WriteFrames(want); err != nil || n != want.Frames() {
			t.Fatalf("write = %d frames, %v", n, err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}

	decoder, err := audio.NewDecoder[T](t.Context(), bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	got := decoder.PCMFormat()
	if got.RateHz != format.RateHz || got.Encoding != format.Encoding || !slices.Equal(got.Layout, format.Layout) {
		t.Fatalf("decoded format = %+v, want %+v", got, format)
	}
	if want.Frames() > 0 {
		block, err := decoder.NextBlock()
		if err != nil || len(block) != len(want) {
			t.Fatalf("decoded block = %v, %v", block, err)
		}
		for ch, plane := range block {
			if !slices.Equal(plane, want[ch]) {
				t.Fatalf("channel %d = %v, want %v", ch, plane, want[ch])
			}
		}
	}
	if _, err := decoder.NextBlock(); err != io.EOF {
		t.Fatalf("decode after final frame = %v, want EOF", err)
	}
}
