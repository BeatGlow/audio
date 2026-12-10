package matroska_test

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// seekFile has 20 clusters of four blocks, each block 2000 frames at 8 kHz.
func seekFile(cues bool) []byte {
	var clusters []clusterDef
	for k := range 20 {
		c := clusterDef{ts: uint64(k * 1000)}
		for j := range 4 {
			c.blocks = append(c.blocks, blockDef{track: 1, rel: int16(j * 250), frames: [][]byte{pcm16(2000, k*4+j)}})
		}
		clusters = append(clusters, c)
	}
	return fileDef{tracks: []trackDef{mono16(1, 8000)}, clusters: clusters, cues: cues}.bytes()
}

func TestSeekPacketWithAndWithoutCues(t *testing.T) {
	with, without := seekFile(true), seekFile(false)
	for _, target := range []int64{0, 1, 1999, 2000, 2001, 7999, 8000, 8001, 15000, 79999, 80000, 159999, 160000, 1 << 40} {
		var landed [2]int64
		for i, file := range [][]byte{with, without} {
			d := open(t, file, media.DemuxOptions{}).(media.PacketSeeker)
			got, err := d.SeekPacket(0, target)
			if err != nil {
				t.Fatalf("seek %d: %v", target, err)
			}
			landed[i] = got
			next, err := d.(media.Demuxer).ReadPacket()
			if err != nil || next.PTS != got {
				t.Fatalf("seek %d: next packet at %d (%v), landed %d", target, next.PTS, err, got)
			}
			want := min(target/2000*2000, 158000)
			if got != want {
				t.Errorf("cues=%v: seek %d landed %d, want %d", i == 0, target, got, want)
			}
			// The packets after the landing are the rest of the file, in order.
			rest := packets(t, d.(media.Demuxer))
			if int64(len(rest)) != (160000-got)/2000-1 {
				t.Errorf("seek %d: %d packets after the landing", target, len(rest))
			}
		}
		if landed[0] != landed[1] {
			t.Errorf("seek %d: cues land at %d, the index at %d", target, landed[0], landed[1])
		}
	}
	// A bad cue falls back to the cluster index.
	bad := bytes.Clone(with)
	// Break the first cue position by finding the Cues element.
	if i := bytes.LastIndex(bad, []byte{0x1c, 0x53, 0xbb, 0x6b}); i > 0 {
		for j := i; j < len(bad)-1; j++ {
			if bad[j] == 0xf1 && bad[j+1] == 0x81 {
				bad[j+2] += 7
			}
		}
	}
	d := open(t, bad, media.DemuxOptions{}).(media.PacketSeeker)
	if got, err := d.SeekPacket(0, 50000); err != nil || got != 50000 {
		t.Errorf("seek with bad cues = %d, %v", got, err)
	}
}

func TestReaderSeeksWithoutDecoderState(t *testing.T) {
	file := seekFile(true)
	full := drain[int32](t, newReader[int32](t, file), 700)
	if full.Frames() != 160000 {
		t.Fatalf("%d frames", full.Frames())
	}
	r := newReader[int32](t, file)
	for _, target := range []int{0, 1999, 2000, 33333, 159999, 100, 80000} {
		if err := r.(interface{ SeekFrame(int64) error }).SeekFrame(int64(target)); err != nil {
			t.Fatal(err)
		}
		want := slice(full, target, target+500)
		got, err := drainN(r, want.Frames())
		if err != nil || !slices.Equal(got, want[0]) {
			t.Errorf("seek %d differs (%v)", target, err)
		}
	}
	_ = context.Background
}

func drainN(r media.Reader[int32], n int) ([]int32, error) {
	out := make([]int32, n)
	_, err := r.ReadFrames([][]int32{out})
	return out, err
}

// TestVorbisSeeksAreFrameExact checks that a seek in Vorbis, whose block
// times only have the resolution of a millisecond, lands on the frame asked.
func TestVorbisSeeksAreFrameExact(t *testing.T) {
	b := readFile(t, filepath.Join("..", "..", "..", "testdata", "vorbis-stereo.webm"))
	full := drain[int16](t, newReader[int16](t, b), 1237)
	r := newReader[int16](t, b)
	seeker := r.(audio.FrameSeeker)
	for _, target := range []int{4095, 5000, 10000, 0, 17919, 4095} {
		if err := seeker.SeekFrame(int64(target)); err != nil {
			t.Fatalf("seek %d: %v", target, err)
		}
		want := slice(full, target, target+3000)
		got := make(audio.Buffer[int16], len(want))
		for ch := range got {
			got[ch] = make([]int16, want.Frames())
		}
		n, err := r.ReadFrames(got)
		if err != nil && err != io.EOF {
			t.Fatalf("read after seek %d: %v", target, err)
		}
		if n != want.Frames() || !equalBuffers(slice(got, 0, n), want) {
			t.Errorf("seek %d: PCM differs from the full decode", target)
		}
	}
}
