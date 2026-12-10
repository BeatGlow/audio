package stm_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/stm"
)

// Load must decode the same module as Parse and expose the title as the
// Title tag; otherwise players show no name for STM files opened from a stream.
func TestLoadMatchesParseAndReportsTitle(t *testing.T) {
	data := moduleFixture(21)
	loaded, err := stm.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := stm.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded, parsed) {
		t.Fatal("Load and Parse disagree for the same bytes")
	}
	if got := loaded.Metadata().Title(); got != "Fixture" {
		t.Fatalf("Title = %q, want Fixture", got)
	}
	if got := (&stm.Module{}).Metadata().Title(); got != "" {
		t.Fatalf("untitled module reports Title %q", got)
	}
}

// A truncated file must be rejected instead of returning a partial module.
func TestLoadRejectsTruncatedFile(t *testing.T) {
	data := moduleFixture(21)
	for _, n := range []int{0, 20, 47, 1000} {
		if _, err := stm.Load(bytes.NewReader(data[:n])); err == nil {
			t.Errorf("Load of %d bytes succeeded", n)
		}
	}
}
