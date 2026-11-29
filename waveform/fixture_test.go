package waveform_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
)

func readMediaFixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodedFormat(rate int, layout audio.Layout, kind audio.Kind, depth int) audio.Format {
	return audio.Format{
		RateHz: rate,
		Layout: layout,
		Encoding: audio.Encoding{
			Kind: kind,
			Bits: depth,
		},
	}
}

func mp4TestBox(kind string, parts ...[]byte) []byte {
	size := 8
	for _, part := range parts {
		size += len(part)
	}
	box := make([]byte, 4, size)
	binary.BigEndian.PutUint32(box, uint32(size))
	box = append(box, kind...)
	for _, part := range parts {
		box = append(box, part...)
	}
	return box
}
