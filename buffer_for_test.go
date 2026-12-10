package audio_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
)

type plainSink struct{ layout audio.Layout }

func (s plainSink) PCMFormat() audio.Format {
	return audio.Format{RateHz: 48000, Layout: s.layout}
}
func (plainSink) WriteFrames(audio.Buffer[float32]) (int, error) { return 0, nil }

type hintSink struct {
	plainSink
	frames int
}

func (s hintSink) PreferredBlockFrames() int { return s.frames }

// BufferFor must size blocks from the sink layout and its BlockSizeHint, and
// return nil rather than a buffer a sink cannot write.
func TestBufferFor_SizesFromLayoutAndBlockSizeHint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sink   audio.Sink[float32]
		planes int
		frames int
	}{
		{"no hint", plainSink{audio.StereoLayout}, 2, 256},
		{"hint", hintSink{plainSink{audio.Surround51Layout}, 100}, 6, 100},
		{"zero hint", hintSink{plainSink{audio.MonoLayout}, 0}, 1, 256},
		{"empty layout", plainSink{}, 0, 0},
		{"nil sink", nil, 0, 0},
		{"hint overflows storage", hintSink{plainSink{audio.StereoLayout}, math.MaxInt}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := audio.BufferFor(tc.sink)
			if tc.planes == 0 {
				if b != nil {
					t.Fatalf("got %d planes, want nil", len(b))
				}
				return
			}
			if len(b) != tc.planes {
				t.Fatalf("%d planes, want %d", len(b), tc.planes)
			}
			for i, p := range b {
				if len(p) != tc.frames || cap(p) != tc.frames {
					t.Fatalf("plane %d len %d cap %d, want %d", i, len(p), cap(p), tc.frames)
				}
			}
			for i := range b[0] {
				b[0][i] = 1
			}
			for ch := 1; ch < len(b); ch++ {
				for _, v := range b[ch] {
					if v != 0 {
						t.Fatal("planes overlap")
					}
				}
			}
		})
	}
}
