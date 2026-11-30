//go:build ios || android || (!darwin && !linux) || (linux && !amd64 && !arm64)

package driver

import "context"

func listPlaybackOutputs(context.Context) ([]PlaybackOutput, error) {
	return nil, ErrPlaybackUnsupported
}

func openPlayback(context.Context, string, int, int) (Playback, error) {
	return nil, ErrPlaybackUnsupported
}
