package flac

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
)

func TestFLACDecodeStopsBetweenBlocksWhenCanceled(t *testing.T) {
	const blockFrames = 4096
	data, err := os.ReadFile("../../testdata/mono-levels-16000.flac")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	decoder, err := Open(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var delivered int
	err = decoder.Decode(func(block [][]int32) {
		delivered += len(block[0])
		cancel()
	})
	if !errors.Is(err, context.Canceled) || delivered != blockFrames {
		t.Fatalf("decode after cancellation delivered %d frames and returned %v", delivered, err)
	}
}
