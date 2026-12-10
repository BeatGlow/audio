package mp3_test

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// A seek of the reader must give what a
// continuous decode gives from that frame on, bit for bit, which needs the
// pre-roll to rebuild the bit reservoir and the transform history.

func seekTargets(n int64, r *rand.Rand) []int64 {
	targets := []int64{0, 1, 575, 576, 1151, 1152, 1153, 1057, 1058, n / 3, n / 2, n - 1, n - 1152, n, 0, n / 2, 7}
	for range 40 {
		targets = append(targets, r.Int64N(n))
	}
	return targets
}

func compareSeeks(t *testing.T, name string, data []byte) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		old, err := openNew[float32](t.Context(), onlyReader{bytes.NewReader(data)})
		if err != nil {
			t.Skipf("cannot open: %v", err)
		}
		ref, end := drain(old, len(old.PCMFormat().Layout))
		_ = old.Close()
		if endClass(end) != "eof" {
			t.Skipf("continuous decode ends with %v", end)
		}
		n := int64(len(ref[0]))
		got, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = got.Close() }()
		seeker, ok := got.(audio.FrameSeeker)
		if !ok {
			t.Fatal("a random-access file does not seek")
		}
		if c, _ := got.(audio.FrameCounter).FrameCount(); c != n {
			t.Fatalf("frame count %d, continuous decode has %d", c, n)
		}
		channels := len(ref)
		buf := make(audio.Buffer[float32], channels)
		for ch := range buf {
			buf[ch] = make([]float32, 1500)
		}
		r := rand.New(rand.NewPCG(uint64(len(data)), 7))
		for _, target := range seekTargets(n, r) {
			if target < 0 || target > n {
				continue
			}
			if err := seeker.SeekFrame(target); err != nil {
				t.Fatalf("seek %d: %v", target, err)
			}
			var read int64
			for round := 0; round < 3; round++ {
				k, err := got.ReadFrames(buf)
				want := min(int64(k), n-target-read)
				for ch := range buf {
					if !slices.Equal(buf[ch][:k], ref[ch][target+read:target+read+want]) || int64(k) != want {
						t.Fatalf("after seek %d, read %d: %d frames differ from the continuous decode (channel %d)", target, round, k, ch)
					}
				}
				read += int64(k)
				if err != nil {
					if err != io.EOF || target+read != n {
						t.Fatalf("after seek %d: stopped at %d of %d with %v", target, target+read, n, err)
					}
					break
				}
			}
		}
		if err := seeker.SeekFrame(n + 1); err == nil {
			t.Error("a seek beyond the end succeeded")
		}
		if err := seeker.SeekFrame(-1); err == nil {
			t.Error("a negative seek succeeded")
		}
	})
}

func TestSeeksMatchContinuousDecode(t *testing.T) {
	var all []fixture
	all = append(all, repoFixtures(t)...)
	all = append(all, syntheticFixtures(t)...)
	for _, f := range all {
		compareSeeks(t, f.name, f.data)
	}
	// Streams that need the reservoir to reach back: low bitrates at high
	// sample rates make the smallest frames.
	for _, c := range []struct{ rate, channels, kbps int }{
		{48000, 2, 32}, {44100, 2, 64}, {48000, 1, 32}, {44100, 2, 320},
	} {
		data := encoded(t, c.rate, c.channels, c.kbps, 60000)
		compareSeeks(t, fmt.Sprintf("encoded %d Hz %dch %dk", c.rate, c.channels, c.kbps), data)
	}
}

func TestISOSeeksMatchContinuousDecode(t *testing.T) {
	for _, f := range isoFixtures(t) {
		compareSeeks(t, f.name, f.data)
	}
}

func TestForwardOnlyInputDoesNotSeek(t *testing.T) {
	r, err := media.NewReader[float32](t.Context(), onlyReader{bytes.NewReader(untagged(30))})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if _, ok := r.(audio.FrameSeeker); ok {
		t.Error("forward-only input claims to seek")
	}
	if _, ok := r.(audio.FrameCounter); ok {
		t.Error("forward-only input claims a length that needs a scan")
	}
}
