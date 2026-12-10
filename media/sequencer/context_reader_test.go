package sequencer_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/media/sequencer"
)

// The reader passes reads through until the context is done, then returns
// the context's error without reading.
func TestNewContextReader(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	src := strings.NewReader("abcdef")
	r := sequencer.NewContextReader(ctx, src)
	p := make([]byte, 3)
	if n, err := r.Read(p); n != 3 || err != nil || string(p) != "abc" {
		t.Fatalf("Read = %d, %v, %q; want 3, nil, \"abc\"", n, err, p)
	}
	cancel()
	if n, err := r.Read(p); n != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("Read after cancel = %d, %v; want 0, context.Canceled", n, err)
	}
	if rest, _ := io.ReadAll(src); string(rest) != "def" {
		t.Errorf("the canceled read consumed input: %q left, want \"def\"", rest)
	}
}
