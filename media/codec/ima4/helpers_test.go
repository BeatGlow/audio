package ima4_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func init() { registerFake() }

var ctx = context.Background()

// ---- helpers ----

type blockSource[T audio.Sample] interface {
	NextBlock() (audio.Buffer[T], error)
	PCMFormat() audio.Format
}

func drain[T audio.Sample](t testing.TB, src blockSource[T]) audio.Buffer[T] {
	t.Helper()
	var out audio.Buffer[T]
	for {
		block, err := src.NextBlock()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if out == nil {
			out = make(audio.Buffer[T], len(block))
		}
		for ch := range block {
			out[ch] = append(out[ch], block[ch]...)
		}
	}
}

// count reads every block and returns the frame count without keeping samples.
func count[T audio.Sample](t testing.TB, src blockSource[T]) int {
	t.Helper()
	var frames int
	for {
		block, err := src.NextBlock()
		if errors.Is(err, io.EOF) {
			return frames
		}
		if err != nil {
			t.Fatal(err)
		}
		frames += block.Frames()
	}
}

func newReader[T audio.Sample](t testing.TB, file []byte) media.Reader[T] {
	t.Helper()
	r, err := media.NewReader[T](ctx, bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	return r
}
