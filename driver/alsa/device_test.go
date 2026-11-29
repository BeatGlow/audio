package alsa_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver/alsa"
)

func TestDeviceIsADiscoveryDescriptor(t *testing.T) {
	var device any = new(alsa.Device)
	if _, ok := device.(io.Reader); ok {
		t.Error("ALSA Device advertises byte reads")
	}
	if _, ok := device.(io.Writer); ok {
		t.Error("ALSA Device advertises byte writes")
	}
	if _, ok := device.(interface{ Open() error }); ok {
		t.Error("ALSA Device advertises stream opening")
	}
	if _, ok := device.(io.Closer); ok {
		t.Error("ALSA Device advertises stream closing")
	}
	if _, ok := device.(interface{ BufferFormat() (audio.Format, error) }); ok {
		t.Error("ALSA Device advertises format negotiation")
	}
}

func TestOpenPlaybackRejectsNilContextBeforeOpeningDevice(t *testing.T) {
	var ctx context.Context
	if sink, err := alsa.OpenPlayback[int16](ctx, alsa.PlaybackConfig{}); sink != nil || !errors.Is(err, audio.ErrNilContext) {
		t.Fatalf("nil context ALSA playback returned %v, %v", sink, err)
	}
}
