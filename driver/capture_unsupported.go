//go:build ios || android || (!darwin && !linux) || (linux && !amd64 && !arm64)

package driver

import (
	"context"

	"github.com/BeatGlow/audio"
)

func listCaptureInputs(context.Context) ([]CaptureInput, error) {
	return nil, ErrCaptureUnsupported
}

func platformCapture(context.Context, string, audio.Format) (captureStream, error) {
	return nil, ErrCaptureUnsupported
}
