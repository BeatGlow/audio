package truehd_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The benchmarks decode a stream of a fixture repeated. Each repeat starts with a major sync, so the stream
// decodes as one long run of restarts.

type blockSource[T audio.Sample] interface {
	NextBlock() (audio.Buffer[T], error)
	Close() error
}

func benchDecode[T audio.Sample](b *testing.B, name string, repeat int) {
	data := bytes.Repeat(mustBytes(b, name), repeat)
	run := func(b *testing.B, open func(io.Reader) (blockSource[T], error)) {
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
		run(b, func(r io.Reader) (blockSource[T], error) { return media.NewReader[T](b.Context(), r) })
	})
}

func BenchmarkDecode(b *testing.B) {
	b.Run("51/int32", func(b *testing.B) { benchDecode[int32](b, "48000-51.thd", 100) })
	b.Run("51/float32", func(b *testing.B) { benchDecode[float32](b, "48000-51.thd", 100) })
	b.Run("71-objects/int32", func(b *testing.B) { benchDecode[int32](b, "48000-71-objects.thd", 100) })
	b.Run("stereo96/int32", func(b *testing.B) { benchDecode[int32](b, "96000-stereo.thd", 100) })
}
