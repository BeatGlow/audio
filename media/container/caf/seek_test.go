package caf_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// seekCheck reads a file whole, then seeks to frames and reads from there.
func seekCheck[T audio.Sample](t *testing.T, data []byte, frames []int64) {
	t.Helper()
	r, err := media.NewReader[T](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	whole := drainPlanes(t, r, 777)
	seeker, ok := r.(audio.FrameSeeker)
	if !ok {
		t.Fatal("reader cannot seek")
	}
	for _, frame := range frames {
		if err := seeker.SeekFrame(frame); err != nil {
			t.Fatalf("seek %d: %v", frame, err)
		}
		got := drainPlanes(t, r, 501)
		want := make(audio.Buffer[T], len(whole))
		for ch := range whole {
			want[ch] = whole[ch][frame:]
		}
		if got.Frames() != want.Frames() {
			t.Fatalf("after seek to %d: %d frames, want %d", frame, got.Frames(), want.Frames())
		}
		for ch := range got {
			for i := range got[ch] {
				if got[ch][i] != want[ch][i] {
					t.Fatalf("after seek to %d: channel %d frame %d differs", frame, ch, i)
				}
			}
		}
	}
}

func TestSeekExact(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.file, func(t *testing.T) {
			data := readFixture(t, fx.file)
			targets := []int64{0, 1, 63, 64, 4095, 4096, 4097, int64(fx.frames) - 1, int64(fx.frames), 5000, 100}
			var valid []int64
			for _, f := range targets {
				if f >= 0 && f <= int64(fx.frames) {
					valid = append(valid, f)
				}
			}
			switch {
			case strings.HasPrefix(fx.pack, "f32"):
				seekCheck[float32](t, data, valid)
			case strings.HasPrefix(fx.pack, "f64"):
				seekCheck[float64](t, data, valid)
			default:
				seekCheck[int32](t, data, valid)
			}
		})
	}
}
