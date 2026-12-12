package mp4_test

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// RFC 7845 section 5.1: Config holds the OpusHead, with the output gain at
// bytes 16 and 17 as a little-endian Q7.8 value.
func TestOpusStreamOutputGain(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/opus-progressive.mp4")
	if err != nil {
		t.Fatal(err)
	}
	info, err := media.Probe(context.Background(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range info.Streams {
		if s.Codec != "opus" {
			continue
		}
		db, ok := s.OutputGain()
		want := float64(int16(uint16(s.Config[16])|uint16(s.Config[17])<<8)) / 256
		if !ok || db != want {
			t.Errorf("OutputGain = %v, %v; want %v", db, ok, want)
		}
		return
	}
	t.Fatal("no Opus stream")
}
