package waveform_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

// BenchmarkFileLong measures File on the files in the directory that
// BEATGLOW_WAVEFORM_BENCH names, read from memory, such as five-minute FLACs at 44.1 kHz and
// 96 kHz.
func BenchmarkFileLong(b *testing.B) {
	dir := os.Getenv("BEATGLOW_WAVEFORM_BENCH")
	if dir == "" {
		b.Skip("BEATGLOW_WAVEFORM_BENCH is not set")
	}
	names, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		b.Fatal(err)
	}
	for _, name := range names {
		b.Run(filepath.Base(name), func(b *testing.B) {
			data, err := os.ReadFile(name)
			if err != nil {
				b.Fatal(err)
			}
			reads := &countingReaderAt{r: bytes.NewReader(data)}
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				if _, err := waveform.File(context.Background(), reads, int64(len(data)), waveform.Options{}); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(reads.n)/float64(b.N), "reads/op")
		})
	}
}

type countingReaderAt struct {
	r io.ReaderAt
	n int
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	c.n++
	return c.r.ReadAt(p, off)
}
