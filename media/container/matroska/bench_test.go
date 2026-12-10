package matroska_test

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/matroska"
)

// pcmFile is ten seconds of stereo 48 kHz 16-bit PCM in Matroska.
func pcmFile(b *testing.B) []byte {
	b.Helper()
	f := format(audio.SignedPCM, 16, 48000, audio.StereoLayout)
	var out bytes.Buffer
	c, _ := media.LookupCodec("pcm-s16le")
	w, err := media.NewWriter[int32](context.Background(), &out, matroska.Container{}, c.(media.EncodeCodec), f)
	if err != nil {
		b.Fatal(err)
	}
	if err := batches[int32](w, signalFor[int32](f, 480000), 8192); err != nil {
		b.Fatal(err)
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
	return out.Bytes()
}

func benchDecode(b *testing.B, file []byte) {
	b.Run("new", func(b *testing.B) {
		b.SetBytes(int64(len(file)))
		for range b.N {
			r, err := media.NewReader[float32](context.Background(), bytes.NewReader(file))
			if err != nil {
				b.Fatal(err)
			}
			for {
				if _, err := r.NextBlock(); err != nil {
					if err != io.EOF {
						b.Fatal(err)
					}
					break
				}
			}
			_ = r.Close()
		}
	})
}

func BenchmarkDecodePCM(b *testing.B) { benchDecode(b, pcmFile(b)) }
func BenchmarkDecodeOpus(b *testing.B) {
	benchDecode(b, readFile(b, "../../../testdata/opus-5-1.webm"))
}
func BenchmarkDecodeAAC(b *testing.B) {
	benchDecode(b, readFile(b, "../../../testdata/matroska-aac-lc-stereo.mka"))
}
func BenchmarkDecodeDTS(b *testing.B) {
	benchDecode(b, readFile(b, "../../../testdata/matroska-dts-core-51.mka"))
}

func benchEncode[T audio.Sample](b *testing.B, codec media.CodecID, f audio.Format, frames, batch int) {
	in := signalFor[T](f, frames)
	c, _ := media.LookupCodec(codec)
	b.Run("new", func(b *testing.B) {
		for range b.N {
			w, err := media.NewWriter[T](context.Background(), struct{ io.Writer }{&bytes.Buffer{}}, matroska.Container{}, c.(media.EncodeCodec), f)
			if err != nil {
				b.Fatal(err)
			}
			if err := batches[T](w, in, batch); err != nil {
				b.Fatal(err)
			}
			if err := w.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkEncodePCM(b *testing.B) {
	benchEncode[int32](b, "pcm-s16le", format(audio.SignedPCM, 16, 48000, audio.StereoLayout), 480000, 8192)
}

func BenchmarkEncodeFLAC(b *testing.B) {
	benchEncode[int32](b, "flac", format(audio.SignedPCM, 16, 48000, audio.StereoLayout), 480000, 8192)
}
