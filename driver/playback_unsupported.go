//go:build ios || android || (!darwin && !linux) || (linux && !amd64 && !arm64)

package driver

import "context"

func openPlayback(context.Context, int, int) (Playback, error) {
	return nil, ErrPlaybackUnsupported
}
