package ac3_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The benchmarks decode a stream of a fixture repeated, which is a few
// seconds of audio.

func benchDecode[T audio.Sample](b *testing.B, name string, repeat int) {
	data := bytes.Repeat(mustBytes(b, name), repeat)
	run := func(b *testing.B, open func(io.Reader) (interface {
		NextBlock() (audio.Buffer[T], error)
		Close() error
	}, error)) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		for b.Loop() {
			d, err := open(bytes.NewReader(data))
			if err != nil {
				b.Fatal(err)
			}
			frames := 0
			for {
				blk, err := d.NextBlock()
				if err == io.EOF {
					break
				}
				if err != nil {
					b.Fatal(err)
				}
				frames += blk.Frames()
			}
			if frames == 0 {
				b.Fatal("no frames")
			}
			_ = d.Close()
		}
	}
	b.Run("new", func(b *testing.B) {
		run(b, func(r io.Reader) (interface {
			NextBlock() (audio.Buffer[T], error)
			Close() error
		}, error) {
			return media.NewReader[T](b.Context(), r)
		})
	})
}

func BenchmarkDecode(b *testing.B) {
	b.Run("ac3-5.1/float32", func(b *testing.B) { benchDecode[float32](b, "tones-5.1.ac3", 100) })
	b.Run("ac3-5.1/int32", func(b *testing.B) { benchDecode[int32](b, "tones-5.1.ac3", 100) })
	b.Run("eac3-7.1/float32", func(b *testing.B) { benchDecode[float32](b, "tones-7.1-replacement.eac3", 50) })
	b.Run("eac3-7.1/int32", func(b *testing.B) { benchDecode[int32](b, "tones-7.1-replacement.eac3", 50) })
}
