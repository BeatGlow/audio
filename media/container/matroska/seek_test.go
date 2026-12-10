package matroska_test

import (
	"bytes"
	"context"
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// TestFixtureSeeks seeks around every fixture and compares with the same
// range of a full decode, and checks forward-only reading and the length.
func TestFixtureSeeks(t *testing.T) {
	for _, name := range fixtures(t) {
		t.Run(filepath.Base(name), func(t *testing.T) {
			b := readFile(t, name)
			full := drain[float32](t, newReader[float32](t, b), 1237)
			n := full.Frames()

			fwd, err := media.NewReader[float32](context.Background(), iotest.OneByteReader(bytes.NewReader(b)))
			if err != nil {
				t.Fatalf("forward-only reader: %v", err)
			}
			if _, ok := fwd.(audio.FrameSeeker); ok {
				t.Error("forward-only reader can seek")
			}
			if got := drain[float32](t, fwd, 999); !equalBuffers(got, full) {
				t.Error("forward-only PCM differs")
			}

			cur := newReader[float32](t, b)
			if c, ok := cur.(audio.FrameCounter); ok {
				if count, known := c.FrameCount(); known && count != int64(n) {
					t.Errorf("frame count = %d, decoded %d", count, n)
				} else if known {
					t.Logf("frame count %d", count)
				}
			}
			seeker, ok := cur.(audio.FrameSeeker)
			if !ok {
				t.Fatal("reader cannot seek")
			}
			for _, target := range []int64{0, 1, min(1000, int64(n)), int64(n) / 2, int64(n) - 1, 7, int64(n) / 3, 0} {
				if err := seeker.SeekFrame(target); err != nil {
					t.Fatalf("seek %d: %v", target, err)
				}
				want := slice(full, int(target), int(target)+3000)
				got := make(audio.Buffer[float32], len(want))
				for ch := range got {
					got[ch] = make([]float32, want.Frames())
				}
				read, err := cur.ReadFrames(got)
				if err != nil && err != io.EOF {
					t.Fatalf("read after seek %d: %v", target, err)
				}
				if read != want.Frames() {
					t.Fatalf("seek %d read %d frames, want %d", target, read, want.Frames())
				}
				// Opus and Dolby decoders carry state, so the pre-roll leaves a
				// small difference from a continuous decode.
				tol := 0.0
				switch {
				case strings.Contains(name, "opus"):
					tol = 0.02
				case strings.Contains(name, "ac3"):
					tol = 5e-5
				}
				if maxDiff(got, want) > tol {
					t.Errorf("seek %d: PCM differs from the full decode (maxdiff %g)", target, maxDiff(got, want))
				}
			}
		})
	}
}

func maxDiff(a, b audio.Buffer[float32]) float64 {
	var m float64
	for ch := range a {
		for i := range a[ch] {
			m = max(m, math.Abs(float64(a[ch][i]-b[ch][i])))
		}
	}
	return m
}
