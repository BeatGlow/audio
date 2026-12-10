//go:build ios || android || (!darwin && !linux) || (linux && !amd64 && !arm64)

package driver

import "context"

func listPlaybackOutputs(context.Context) ([]PlaybackOutput, error) {
	return nil, ErrUnsupported
}

func platformBackend(context.Context, string) (backend, error) {
	return nil, ErrUnsupported
}
