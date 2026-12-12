//go:build !android && (amd64 || arm64)

package driver

import (
	"context"

	"github.com/BeatGlow/audio"
)

// The linux capture backend is not wired in yet.

func listCaptureInputs(context.Context) ([]CaptureInput, error) {
	return nil, ErrCaptureUnsupported
}

func platformCapture(context.Context, string, audio.Format) (captureStream, error) {
	return nil, ErrCaptureUnsupported
}
