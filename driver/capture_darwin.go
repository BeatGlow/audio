//go:build darwin && !ios

package driver

import (
	"context"

	"github.com/BeatGlow/audio"
)

// The darwin capture backend is not wired in yet.

func listCaptureInputs(context.Context) ([]CaptureInput, error) {
	return nil, ErrCaptureUnsupported
}

func platformCapture(context.Context, string, audio.Format) (captureStream, error) {
	return nil, ErrCaptureUnsupported
}
