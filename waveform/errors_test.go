package waveform_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/waveform"
)

// Callers branch on the shared sentinels, so a waveform failure must match them
// as well as the package's own errors.
func TestWaveFormErrorsMatchSharedSentinels(t *testing.T) {
	noise := bytes.Repeat([]byte{0x5a, 0xa5, 0x13}, 100)
	_, err := waveform.File(t.Context(), bytes.NewReader(noise), int64(len(noise)), waveform.Options{})
	if !errors.Is(err, waveform.ErrFormat) || !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("unrecognized input: %v, want ErrFormat and media.ErrUnsupported", err)
	}

	_, err = waveform.File(t.Context(), nil, 0, waveform.Options{})
	if !errors.Is(err, waveform.ErrFormat) || !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("nil input: %v, want ErrFormat and media.ErrUnsupported", err)
	}

	_, err = waveform.File(t.Context(), bytes.NewReader(noise), int64(len(noise)), waveform.Options{Points: -1})
	if !errors.Is(err, waveform.ErrOptions) || !errors.Is(err, audio.ErrFormat) {
		t.Errorf("negative points: %v, want ErrOptions and audio.ErrFormat", err)
	}
}
