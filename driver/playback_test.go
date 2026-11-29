package driver

import (
	"context"
	"errors"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/wave"
)

func TestOpenPlaybackRejectsNilContextBeforeOpeningDevice(t *testing.T) {
	var ctx context.Context
	if sink, err := OpenPlayback(ctx, 0, 2); sink != nil || !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context default playback returned %v, %v", sink, err)
	}
}
