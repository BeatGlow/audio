package alsa_test

import (
	"io"
	"testing"

	"github.com/BeatGlow/audio/driver/alsa"
)

func TestDeviceDoesNotAdvertiseByteIO(t *testing.T) {
	var device any = new(alsa.Device)
	if _, ok := device.(io.Reader); ok {
		t.Error("ALSA Device advertises byte reads")
	}
	if _, ok := device.(io.Writer); ok {
		t.Error("ALSA Device advertises byte writes")
	}
}
