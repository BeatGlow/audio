package mp4_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	medaac "github.com/BeatGlow/audio/media/codec/aac"
	"github.com/BeatGlow/audio/media/container/mp4"
)

func benchDecode(b *testing.B, raw []byte) {
	dst := make(audio.Buffer[float32], 2)
	for i := range dst {
		dst[i] = make([]float32, 4096)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		src, err := media.NewReader[float32](b.Context(), bytes.NewReader(raw))
		if err != nil {
			b.Fatal(err)
		}
		d := dst
		if n := len(src.PCMFormat().Layout); n != len(d) {
			d = make(audio.Buffer[float32], n)
			for i := range d {
				d[i] = make([]float32, 4096)
			}
		}
		for {
			_, err := src.ReadFrames(d)
			if err == io.EOF {
				break
			}
			if err != nil {
				b.Fatal(err)
			}
		}
		_ = src.(io.Closer).Close()
	}
}

func BenchmarkDecode(b *testing.B) {
	alacFile, _ := alacFile(b, 200000)
	cases := map[string][]byte{
		"aac-lc": fixture(b, "aac-lc-stereo-44100.m4a"),
		"he-aac": fixture(b, "mp4-aac-he-v1-stereo.m4a"),
		"alac":   alacFile,
		"opus":   fixture(b, "opus-progressive.mp4"),
	}
	for name, raw := range cases {
		b.Run(name+"/new", func(b *testing.B) { benchDecode(b, raw) })
	}
}

func BenchmarkEncode(b *testing.B) {
	f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
	in := floatSignal(2, 200000)
	b.Run("aac/new", func(b *testing.B) {
		for b.Loop() {
			w := &memFile{}
			enc, _ := media.NewWriter[float32](b.Context(), w, mp4.Container{}, medaac.Codec{}, f)
			_ = writeBatches[float32](enc, in, 4096)
			_ = enc.Close()
		}
	})
	g := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	pcm := intSignal(2, 200000, 16)
	b.Run("alac/new", func(b *testing.B) {
		for b.Loop() {
			w := &memFile{}
			enc, _ := media.NewWriter[int32](b.Context(), w, mp4.Container{}, codecALAC(b), g)
			_ = writeBatches[int32](enc, pcm, 4096)
			_ = enc.Close()
		}
	})
}
