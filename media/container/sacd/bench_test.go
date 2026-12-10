package sacd_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/sacd"
)

// The benchmarks read ten seconds of a stereo DSD image as packed bytes,
// through the demuxer.

func BenchmarkReadDSD(b *testing.B) {
	const frames = 750
	image := buildImage(imageSpec{areas: []areaSpec{{channels: 2, frames: frames, tracks: [][2]int{{0, frames}}}}})
	size := int64(frames * 2 * frameBytes)
	buf := make([]byte, 64<<10)
	b.Run("new", func(b *testing.B) {
		b.SetBytes(size)
		b.ReportAllocs()
		for b.Loop() {
			r := bytes.NewReader(image)
			d, err := sacd.Container{}.NewDemuxer(b.Context(), media.Input{Reader: r, At: r, Size: r.Size()}, media.DemuxOptions{})
			if err != nil {
				b.Fatal(err)
			}
			src, err := media.NewDSDSource(d, 0)
			if err != nil {
				b.Fatal(err)
			}
			n, err := io.CopyBuffer(io.Discard, struct{ io.Reader }{src}, buf)
			if err != nil || n != size {
				b.Fatalf("%d bytes, %v", n, err)
			}
			_ = src.Close()
		}
	})
}

// BenchmarkSeek measures a seek to the middle of a long area.
func BenchmarkSeek(b *testing.B) {
	const frames = 4000
	image := buildImage(imageSpec{areas: []areaSpec{{channels: 2, frames: frames, tracks: [][2]int{{0, frames}}}}})
	r := bytes.NewReader(image)
	d, err := sacd.Container{}.NewDemuxer(b.Context(), media.Input{Reader: r, At: r, Size: r.Size()}, media.DemuxOptions{})
	if err != nil {
		b.Fatal(err)
	}
	seeker := d.(media.PacketSeeker)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if _, err := seeker.SeekPacket(0, int64(i*37%frames)*37632); err != nil {
			b.Fatal(err)
		}
		if _, err := d.ReadPacket(); err != nil {
			b.Fatal(err)
		}
	}
}
