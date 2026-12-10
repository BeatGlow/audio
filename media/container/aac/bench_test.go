package aac_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	mediaaac "github.com/BeatGlow/audio/media/codec/aac"
	adtsmux "github.com/BeatGlow/audio/media/container/aac"
)

// The benchmarks run ten seconds of stereo audio.

func benchStream(b *testing.B) []byte {
	b.Helper()
	var out memFile
	w, err := media.NewWriter[float32](b.Context(), &out, adtsmux.Container{}, mediaaac.Codec{}, f32(44100, audio.StereoLayout))
	if err != nil {
		b.Fatal(err)
	}
	if err := feed(w, tone(2, 441000, 3)); err != nil {
		b.Fatal(err)
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
	return out.buf
}

func BenchmarkDecode(b *testing.B) {
	data := benchStream(b)
	run := func(b *testing.B, open func(io.Reader) (interface {
		NextBlock() (audio.Buffer[int32], error)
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
			if frames < 441000 {
				b.Fatalf("%d frames", frames)
			}
			_ = d.Close()
		}
	}
	b.Run("new", func(b *testing.B) {
		run(b, func(r io.Reader) (interface {
			NextBlock() (audio.Buffer[int32], error)
			Close() error
		}, error) {
			return media.NewReader[int32](b.Context(), r)
		})
	})
}

func BenchmarkEncode(b *testing.B) {
	pcm := tone(2, 441000, 3)
	format := f32(44100, audio.StereoLayout)
	b.Run("new", func(b *testing.B) {
		b.SetBytes(int64(441000 * 8))
		b.ReportAllocs()
		for b.Loop() {
			var out memFile
			w, err := media.NewWriter[float32](b.Context(), &out, adtsmux.Container{}, mediaaac.Codec{}, format)
			if err != nil {
				b.Fatal(err)
			}
			if err := feed(w, pcm); err != nil {
				b.Fatal(err)
			}
			if err := w.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
