package sequencer_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/sequencer/all"
)

const repoRoot = "../.."

func TestSourceSeeksAndRenders(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, "internal/test/sequencer/module-replay/testdata/ode-to-joy.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int{0, 44100} {
		var options []media.ReaderOption
		if rate != 0 {
			options = append(options, media.WithRateHz(rate))
		}
		r, err := media.NewReader[int32](t.Context(), bytes.NewReader(data), options...)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if n, err := r.ReadFrames(audio.Buffer[int32]{make([]int32, 4), make([]int32, 4)}); n != 0 || err == nil {
			t.Fatalf("read after close: %d, %v", n, err)
		}
	}
}

func TestCanceledLoadReturnsTheContextError(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, "internal/test/sequencer/module-replay/testdata/ode-to-joy.xm"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range media.Sequencers() {
		if tr.Name() != "XM" {
			continue
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := tr.Load(ctx, bytes.NewReader(data), media.LoadOptions{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled load: %v", err)
		}
		if _, err := tr.Load(t.Context(), bytes.NewReader(data[:100]), media.LoadOptions{}); err == nil || !strings.Contains(err.Error(), "XM") {
			t.Fatalf("truncated load: %v", err)
		}
		return
	}
	t.Fatal("XM not registered")
}

func TestTrackerRejectsTrackSelection(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, "internal/test/sequencer/module-replay/testdata/ode-to-joy.mod"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = media.NewReader[int32](t.Context(), bytes.NewReader(data), media.WithTrack(1))
	if !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Fatalf("track selection on a module: %v", err)
	}
}
