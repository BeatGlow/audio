package wavpack_test

import (
	"context"
	"errors"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/wavpack"
)

// The decoder must refuse a nil or canceled context and a stream without a
// valid WavPack configuration, with errors callers can test for, rather than
// building a decoder that fails on the first packet.
func TestNewDecoderRejectsBadArguments(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (wavpack.Codec{}).NewDecoder(nil, media.Stream{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Errorf("nil context: err = %v", err)
	}
	if _, err := (wavpack.Codec{}).NewDecoder(canceled, media.Stream{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context: err = %v", err)
	}
	if _, err := (wavpack.Codec{}).NewDecoder(context.Background(), media.Stream{Config: []byte{1, 2, 3}}); err == nil {
		t.Error("garbage configuration accepted")
	}
}
