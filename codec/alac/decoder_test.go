package alac_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/alac"
)

func TestALACPlaybackUsesTheSharedMP4MetadataReader(t *testing.T) {
	data := readALACFixture(t, "alac-left-44100.m4a")
	movie := bytes.LastIndex(data, []byte("moov")) - 4
	if movie < 0 {
		t.Fatal("ALAC fixture is missing its movie box")
	}
	box := func(kind string, payload []byte) []byte {
		head := binary.BigEndian.AppendUint32(nil, uint32(len(payload)+8))
		return append(append(head, kind...), payload...)
	}
	value := append(binary.BigEndian.AppendUint32(make([]byte, 0, 8), 1), 0, 0, 0, 0)
	value = append(value, "Lossless title"...)
	meta := box("meta", append(make([]byte, 4), box("ilst", box("\xa9nam", box("data", value)))...))
	data = append(data, box("udta", meta)...)
	binary.BigEndian.PutUint32(data[movie:], uint32(len(data)-movie))
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decoder.Close() }()
	if got := decoder.Metadata().Title(); got != "Lossless title" {
		t.Fatalf("ALAC title = %q", got)
	}
	block, err := decoder.NextBlock()
	if err != nil || len(block) != 2 || block.Frames() != 4096 {
		t.Fatalf("ALAC packet was changed by metadata reading: %v", err)
	}
	for i, left := range block[0] {
		if left != 16_384 || block[1][i] != 0 {
			t.Fatalf("frame %d = (%d, %d), want (16384, 0)", i, left, block[1][i])
		}
	}
}

func TestALACStopsOnCancellationAndRejectsInvalidInputs(t *testing.T) {
	fixture := readALACFixture(t, "alac-multi-packet.m4a")
	t.Run("cancellation after first frame", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		decoder, err := alac.Open(ctx, bytes.NewReader(fixture))
		if err != nil {
			t.Fatal(err)
		}
		var received int
		err = decoder.Decode(func(block [][]int32) {
			received += len(block[0])
			cancel()
		})
		if !errors.Is(err, context.Canceled) || received != 4096 {
			t.Fatalf("decoded %d frames after cancellation, error %v", received, err)
		}
	})
	t.Run("open requires seeking", func(t *testing.T) {
		data := bytes.Clone(fixture)
		if _, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(data)); !errors.Is(err, audio.ErrSeekRequired) {
			t.Fatalf("open returned %v, want the seek requirement", err)
		}
	})
	t.Run("metadata box size must stay within the movie", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			limit bool
		}{
			{
				"oversized extended box",
				false,
			},
			{
				"header crossing its parent",
				true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				data := bytes.Clone(fixture)
				table := bytes.LastIndex(data, []byte("stbl")) - 4
				entry := table + 8 // stsd is the first child box.
				binary.BigEndian.PutUint32(data[entry:], 1)
				binary.BigEndian.PutUint64(data[entry+8:], 1<<63-1)
				if tc.limit {
					binary.BigEndian.PutUint32(data[table:], 20)
				}
				if _, err := alac.Open(t.Context(), bytes.NewReader(data)); !errors.Is(err, alac.ErrNoTrack) {
					t.Fatalf("open returned %v for invalid MP4 bounds", err)
				}
			})
		}
	})
}

func readALACFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
