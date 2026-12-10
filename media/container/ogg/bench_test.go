package ogg_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/ogg"
)

// Each benchmark decodes or encodes audio through the media API. Run with
//
//	go test ./media/container/ogg -run '^$' -bench . -benchtime 300x -count 5

func benchDecode[T audio.Sample](b *testing.B, file []byte) {
	buf := make(audio.Buffer[T], 2)
	for ch := range buf {
		buf[ch] = make([]T, 4096)
	}
	read := func(src audio.Source[T]) {
		for {
			if _, err := src.ReadFrames(buf); err != nil {
				if err != io.EOF {
					b.Fatal(err)
				}
				return
			}
		}
	}
	b.Run("media", func(b *testing.B) {
		b.SetBytes(int64(len(file)))
		for range b.N {
			r, err := media.NewReader[T](b.Context(), bytes.NewReader(file))
			if err != nil {
				b.Fatal(err)
			}
			read(r)
			_ = r.Close()
		}
	})
}

func benchFile(b *testing.B, f func(w io.Writer) error) []byte {
	var out bytes.Buffer
	if err := f(&out); err != nil {
		b.Fatal(err)
	}
	return out.Bytes()
}

func BenchmarkDecodeOpus(b *testing.B) {
	file := benchFile(b, func(w io.Writer) error {
		return newWrite(b.Context(), w, ogg.CodecOpus, floatFormat(48000, 2), floatSignal(2, 480000), 4800)
	})
	benchDecode[float32](b, file)
}

func BenchmarkDecodeVorbis(b *testing.B) {
	file := benchFile(b, func(w io.Writer) error {
		return newWrite(b.Context(), w, ogg.CodecVorbis, floatFormat(44100, 2), floatSignal(2, 480000), 4800)
	})
	benchDecode[int32](b, file)
}

func BenchmarkDecodeFLAC(b *testing.B) {
	f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	file := benchFile(b, func(w io.Writer) error {
		return newWrite(b.Context(), w, ogg.CodecFLAC, f, intSignal(2, 480000, 16), 4800)
	})
	benchDecode[int32](b, file)
}

func benchEncode[T audio.Sample](b *testing.B, id media.CodecID, f audio.Format, in audio.Buffer[T]) {
	b.Run("media", func(b *testing.B) {
		for range b.N {
			if err := newWrite(b.Context(), io.Discard, id, f, in, 4800); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkEncodeOpus(b *testing.B) {
	benchEncode(b, ogg.CodecOpus, floatFormat(48000, 2), floatSignal(2, 240000))
}

func BenchmarkEncodeVorbis(b *testing.B) {
	benchEncode(b, ogg.CodecVorbis, floatFormat(44100, 2), floatSignal(2, 240000))
}

func BenchmarkEncodeFLAC(b *testing.B) {
	f := audio.Format{RateHz: 44100, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	benchEncode(b, ogg.CodecFLAC, f, intSignal(2, 240000, 16))
}

// BenchmarkDemux measures the container alone: packets of a long file.
func BenchmarkDemux(b *testing.B) {
	file := benchFile(b, func(w io.Writer) error {
		return newWrite(b.Context(), w, ogg.CodecOpus, floatFormat(48000, 2), floatSignal(2, 4800000), 4800)
	})
	b.SetBytes(int64(len(file)))
	for range b.N {
		d, err := ogg.Container{}.NewDemuxer(b.Context(), media.Input{Reader: bytes.NewReader(file), Size: -1}, media.DemuxOptions{})
		if err != nil {
			b.Fatal(err)
		}
		for {
			if _, err := d.ReadPacket(); err != nil {
				if err != io.EOF {
					b.Fatal(err)
				}
				break
			}
		}
	}
}
