package alsa_test

import (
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
