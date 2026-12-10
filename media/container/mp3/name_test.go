package mp3_test

import (
	"os"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mp3"
)

// A leading ID3 tag wraps the MP3 stream; the file is still named for the
// container that holds its audio.
func TestProbeNamesContainerInsideID3(t *testing.T) {
	f, err := os.Open("../../../testdata/mp3-gapless-mono-44100.mp3")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 3)
	if _, err := f.ReadAt(head, 0); err != nil || string(head) != "ID3" {
		t.Fatalf("fixture does not start with an ID3 tag: %q %v", head, err)
	}
	info, err := media.Probe(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if info.Container != mp3.Name {
		t.Fatalf("Container = %q, want %q", info.Container, mp3.Name)
	}
}
