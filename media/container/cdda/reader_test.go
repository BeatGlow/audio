package cdda_test

import (
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// readAll reads every frame of a reader as int16 planes.
func readAll(t testing.TB, r media.Reader[int32]) [2][]int32 {
	t.Helper()
	var out [2][]int32
	buf := audio.Buffer[int32]{make([]int32, 5000), make([]int32, 5000)}
	for {
		n, err := r.ReadFrames(buf)
		out[0] = append(out[0], buf[0][:n]...)
		out[1] = append(out[1], buf[1][:n]...)
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// The reader hands an input container the caller's handle.
func TestReaderOpensDiscs(t *testing.T) {
	path := writeDisc(t)
	want := discPCM(10, 20, 21, 30)
	open := func(r io.Reader, o ...media.ReaderOption) media.Reader[int32] {
		t.Helper()
		rd, err := media.NewReader[int32](t.Context(), r, o...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rd.Close() })
		return rd
	}
	rd := open(openFile(t, path))
	got := readAll(t, rd)
	for ch := range got {
		if !slices.EqualFunc(got[ch], want[ch], func(a int32, b int16) bool { return a == int32(b) }) {
			t.Fatalf("channel %d differs from the disc", ch)
		}
	}
	if n, ok := rd.(audio.FrameCounter).FrameCount(); !ok || n != int64(len(want[0])) {
		t.Fatalf("frame count %d, %v", n, ok)
	}
	if err := rd.(audio.FrameSeeker).SeekFrame(3*588 - 1); err != nil {
		t.Fatal(err)
	}
	tail := readAll(t, rd)
	if !slices.EqualFunc(tail[1], want[1][3*588-1:], func(a int32, b int16) bool { return a == int32(b) }) {
		t.Fatal("PCM after the seek differs from the disc")
	}
	one := open(openFile(t, path), media.WithTrack(1))
	if n, _ := one.(audio.FrameCounter).FrameCount(); n != 2*588 {
		t.Fatalf("track 1 has %d frames", n)
	}
	drive := open(&fakeDrive{toc: enhancedTOC}, media.WithTrack(2))
	if n, _ := drive.(audio.FrameCounter).FrameCount(); n != 588 {
		t.Fatalf("drive track 2 has %d frames", n)
	}
}
