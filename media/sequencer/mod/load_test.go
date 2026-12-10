package mod_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer/mod"
)

// Load decodes the same module as Parse; a truncated header is an error, not
// a half-filled module.
func TestLoadMatchesParseAndRejectsTruncation(t *testing.T) {
	const headerSize = 1084
	data := make([]byte, headerSize+64*4*4)
	copy(data[1080:headerSize], "M.K.")
	data[950] = 1
	loaded, err := mod.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := mod.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded, parsed) {
		t.Fatal("Load and Parse disagree for the same bytes")
	}
	if _, err := mod.Load(bytes.NewReader(data[:headerSize-1])); err == nil {
		t.Fatal("Load accepted a truncated header")
	}
}
