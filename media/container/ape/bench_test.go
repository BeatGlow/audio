package ape_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The benchmarks decode a fixture.
// The fixtures are short, so the cost of opening counts as much as the
// decoding, as it does for a player that opens many files.

func benchDecode[T audio.Sample](b *testing.B, name string) {
	data := readFixture(b, name)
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
	b.Run("normal16-seek", func(b *testing.B) { benchDecode[int32](b, "normal16-seek") })
	b.Run("insane32", func(b *testing.B) { benchDecode[int32](b, "insane32") })
	b.Run("surround7-24", func(b *testing.B) { benchDecode[int32](b, "surround7-24") })
	b.Run("archive3920-normal16", func(b *testing.B) { benchDecode[int32](b, "archive3920-normal16") })
	b.Run("float-stereo", func(b *testing.B) { benchDecode[float32](b, "float-stereo") })
}
