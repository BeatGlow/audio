package dsf_test

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/dsf"
)

func benchDecode(b *testing.B, data []byte, open func() (audio.Source[float64], error)) {
	buf := audio.Buffer[float64]{make([]float64, 4096), make([]float64, 4096)}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		r, err := open()
		if err != nil {
			b.Fatal(err)
		}
		for {
			if _, err := r.ReadFrames(buf); err != nil {
				break
			}
		}
		_ = r.(io.Closer).Close()
	}
}

func BenchmarkDecode(b *testing.B) {
	data := dsfFile(b, 64, 44100, 2, 44100, 0)
	b.Run("new", func(b *testing.B) {
		benchDecode(b, data, func() (audio.Source[float64], error) {
			return media.NewReader[float64](context.Background(), bytes.NewReader(data))
		})
	})
}

func BenchmarkNativeDSD(b *testing.B) {
	data := dsfFile(b, 64, 44100, 2, 44100, 0)
	p := make([]byte, 32768)
	run := func(b *testing.B, open func() (media.DSDSource, error)) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		for b.Loop() {
			s, err := open()
			if err != nil {
				b.Fatal(err)
			}
			for {
				if _, err := s.Read(p); err != nil {
					break
				}
			}
		}
	}
	b.Run("new", func(b *testing.B) {
		run(b, func() (media.DSDSource, error) {
			d, err := dsf.Container{}.NewDemuxer(context.Background(), media.Input{
				Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data)),
			}, media.DemuxOptions{})
			if err != nil {
				return nil, err
			}
			return media.NewDSDSource(d, 0)
		})
	})
}

func BenchmarkEncode(b *testing.B) {
	f := pcmFormat(44100, 2)
	pcm := signal(2, 22050)
	for _, declared := range []bool{false, true} {
		name := "unknown"
		if declared {
			name = "declared"
		}
		b.Run(name+"/new", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var out memFile
				writeNew(b, 64, f, pcm, &out, declared)
			}
		})
	}
}
