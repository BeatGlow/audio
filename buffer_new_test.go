package audio_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
)

// Encoders hand NewBuffer planes to code that appends to or reslices them,
// so a plane must not be able to write into the next one.
func TestNewBufferPlanesAreIndependent(t *testing.T) {
	b := audio.NewBuffer[int32](3, 4)
	if b.Channels() != 3 || b.Frames() != 4 {
		t.Fatalf("got %d channels of %d frames", b.Channels(), b.Frames())
	}
	for ch := range b {
		if cap(b[ch]) != 4 {
			t.Fatalf("plane %d has capacity %d, want 4", ch, cap(b[ch]))
		}
	}
	b[0] = append(b[0], 7)
	for ch := 1; ch < 3; ch++ {
		for _, v := range b[ch] {
			if v != 0 {
				t.Fatalf("append to plane 0 changed plane %d", ch)
			}
		}
	}
}

// A sink with no channels or an absurd size has no buffer, and callers test
// for nil instead of crashing on a failed allocation.
func TestNewBufferRejectsBadSizes(t *testing.T) {
	for _, tt := range []struct{ channels, frames int }{
		{0, 4}, {-1, 4}, {2, -1}, {2, math.MaxInt/2 + 1},
	} {
		if b := audio.NewBuffer[float32](tt.channels, tt.frames); b != nil {
			t.Fatalf("NewBuffer(%d, %d) = %v, want nil", tt.channels, tt.frames, b)
		}
	}
	if b := audio.NewBuffer[float32](2, 0); b.Channels() != 2 || b.Frames() != 0 {
		t.Fatal("zero frames must still give one empty plane per channel")
	}
}
