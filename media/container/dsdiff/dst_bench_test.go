package dsdiff_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/dsdiff"
)

// BenchmarkDecodeDST reads the DST compressed fixture as native DSD, so the
// time is the DST frame decoder and not the DSD to PCM filter.
func BenchmarkDecodeDST(b *testing.B) {
	data, err := os.ReadFile("../../../testdata/stereo-dst.dff")
	if errors.Is(err, os.ErrNotExist) || bytes.HasPrefix(data, []byte("version https://git-lfs")) {
		b.Skip("fixture missing or an LFS pointer")
	}
	if err != nil {
		b.Fatal(err)
	}
	p := make([]byte, 32768)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	var want int
	for b.Loop() {
		d, err := dsdiff.Container{}.NewDemuxer(context.Background(), media.Input{
			Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data)),
		}, media.DemuxOptions{})
		if err != nil {
			b.Fatal(err)
		}
		s, err := media.NewDSDSource(d, 0)
		if err != nil {
			b.Fatal(err)
		}
		total := 0
		for {
			n, err := s.Read(p)
			total += n
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				b.Fatal(err)
			}
		}
		if total == 0 || want != 0 && total != want {
			b.Fatalf("read %d bytes, want %d", total, want)
		}
		want = total
	}
}
