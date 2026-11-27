package alsa_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/BeatGlow/audio/driver/alsa"
)

func TestDeviceByteIOReportsUnsupported(t *testing.T) {
	device := &alsa.Device{}
	for _, operation := range []struct {
		name     string
		transfer func([]byte) (int, error)
	}{
		{"read", device.Read},
		{"write", device.Write},
	} {
		t.Run(operation.name, func(t *testing.T) {
			for _, buffer := range [][]byte{nil, {1, 2, 3, 4}} {
				before := bytes.Clone(buffer)
				if n, err := operation.transfer(buffer); n != 0 || !errors.Is(err, errors.ErrUnsupported) {
					t.Fatalf("transfer with %d bytes returned (%d, %v), want (0, unsupported)", len(buffer), n, err)
				}
				if !bytes.Equal(buffer, before) {
					t.Fatalf("unsupported transfer changed the buffer from %v to %v", before, buffer)
				}
			}
		})
	}
}
