package asf_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The benchmarks decode a fixture. The fixtures are short, so the cost of opening counts as much as the
// decoding, as it does for a player that opens many files.

type blockSource[T audio.Sample] interface {
	NextBlock() (audio.Buffer[T], error)
	Close() error
}

func benchDecode[T audio.Sample](b *testing.B, name string) {
	data := readFixture(b, name)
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
	b.Run("v1", func(b *testing.B) { benchDecode[float32](b, "wma-standard-v1") })
	b.Run("v2", func(b *testing.B) { benchDecode[float32](b, "wma-standard-v2") })
	b.Run("reservoir", func(b *testing.B) { benchDecode[float32](b, "wma-standard-reservoir") })
	b.Run("noise", func(b *testing.B) { benchDecode[float32](b, "wma-standard-noise") })
	b.Run("pro", func(b *testing.B) { benchDecode[float32](b, "wma-pro-51-long") })
	b.Run("voice", func(b *testing.B) { benchDecode[float32](b, "wma-voice-16k") })
	b.Run("lossless", func(b *testing.B) { benchDecode[int32](b, "wma-lossless-16-trim") })
}

// BenchmarkSeek measures a seek into the second half of a file after a first
// seek, the case the checkpoints speed up.
func BenchmarkSeek(b *testing.B) {
	for _, name := range []string{"wma-standard-v2", "wma-standard-reservoir"} {
		data := readFixture(b, name)
		b.Run(name+"/new", func(b *testing.B) { benchSeek(b, data) })
	}
}

func benchSeek(b *testing.B, data []byte) {
	src, err := openNew[float32](b, bytes.NewReader(data))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	pcm, _ := drain[float32](src, 2, 4096)
	total := int64(len(pcm[0]))
	seek := src.(audio.FrameSeeker)
	buf := audio.Buffer[float32]{make([]float32, 256), make([]float32, 256)}
	if err := seek.SeekFrame(1); err != nil {
		b.Fatal(err)
	}
	if _, err := src.ReadFrames(buf); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	i := int64(0)
	for b.Loop() {
		i++
		if err := seek.SeekFrame(total/2 + i%1000); err != nil {
			b.Fatal(err)
		}
		if _, err := src.ReadFrames(buf); err != nil {
			b.Fatal(err)
		}
	}
}
