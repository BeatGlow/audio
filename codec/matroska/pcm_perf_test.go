package matroska_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/matroska"
)

func BenchmarkMatroskaPCMEncode(b *testing.B) {
	benchmarkMatroskaPCM(b, true)
}

func BenchmarkMatroskaPCMDecode(b *testing.B) {
	benchmarkMatroskaPCM(b, false)
}

func benchmarkMatroskaPCM(b *testing.B, encode bool) {
	for _, tc := range []struct {
		name      string
		depth     int
		channels  int
		bigEndian bool
	}{
		{name: "Int16Stereo", depth: 16, channels: 2},
		{name: "Int24Stereo", depth: 24, channels: 2},
		{name: "Int24BigEndian", depth: 24, channels: 2, bigEndian: true},
		{name: "Int32Surround", depth: 32, channels: 6},
	} {
		b.Run(tc.name, func(b *testing.B) {
			format := audio.Format{
				RateHz: 48000, Layout: audio.LayoutFromMask(tc.channels, 0),
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: tc.depth},
			}
			benchmarkMatroskaPCMFormat(b, encode, format, tc.bigEndian, int32(257))
		})
	}
	b.Run("Float32Stereo", func(b *testing.B) {
		format := audio.Format{
			RateHz: 48000, Layout: audio.StereoLayout,
			Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		}
		benchmarkMatroskaPCMFormat(b, encode, format, false, float32(0.25))
	})
}

func benchmarkMatroskaPCMFormat[T audio.Sample](
	b *testing.B, encode bool, format audio.Format, bigEndian bool, sample T,
) {
	const frames, packets = 1024, 64
	channels := len(format.Layout)
	pcm := make(audio.Buffer[T], channels)
	for ch := range pcm {
		pcm[ch] = make([]T, frames)
		for i := range pcm[ch] {
			pcm[ch][i] = sample * T((i+ch)%61-30)
		}
	}
	spec := matroska.PCM{BigEndian: bigEndian}
	b.ReportAllocs()
	packetBytes := int64(frames * channels * format.Encoding.Bits / 8)
	if encode {
		encoder, err := audio.NewEncoder[T](b.Context(), io.Discard, spec, format)
		if err != nil {
			b.Fatal(err)
		}
		b.SetBytes(packetBytes)
		for b.Loop() {
			if n, err := encoder.WriteFrames(pcm); err != nil || n != frames {
				b.Fatalf("write = %d frames, %v", n, err)
			}
		}
		if err := encoder.Close(); err != nil {
			b.Fatal(err)
		}
		return
	}

	var out bytes.Buffer
	encoder, err := audio.NewEncoder[T](b.Context(), &out, spec, format)
	if err != nil {
		b.Fatal(err)
	}
	for range packets {
		if _, err := encoder.WriteFrames(pcm); err != nil {
			b.Fatal(err)
		}
	}
	if err := encoder.Close(); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(packetBytes * packets)
	for b.Loop() {
		decoder, err := audio.NewDecoder[T](b.Context(), bytes.NewReader(out.Bytes()))
		if err != nil {
			b.Fatal(err)
		}
		n := 0
		for {
			block, err := decoder.NextBlock()
			n += block.Frames()
			if err == io.EOF {
				break
			}
			if err != nil {
				b.Fatal(err)
			}
		}
		if err := decoder.Close(); err != nil || n != frames*packets {
			b.Fatalf("decode = %d frames, %v", n, err)
		}
	}
}
