package aiff_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/aiff"
)

// The benchmarks use the real pcm codec.

const benchFrames = 441000 // Ten seconds of 44.1 kHz stereo.

var benchFormat = signedFormat(44100, audio.StereoLayout, 16)

func benchFile(b *testing.B) ([]byte, audio.Buffer[int32]) {
	b.Helper()
	in := signal[int32](benchFormat, benchFrames)
	var file bytes.Buffer
	if err := newEncode(b.Context(), &file, aiff.Container{}, "pcm-s16be", benchFormat, in, media.WithFrameCount(benchFrames)); err != nil {
		b.Fatal(err)
	}
	return file.Bytes(), in
}

func BenchmarkDecodeNew(b *testing.B) {
	file, _ := benchFile(b)
	dst := audio.Buffer[int32]{make([]int32, 4096), make([]int32, 4096)}
	b.SetBytes(int64(len(file)))
	for b.Loop() {
		d, err := media.NewReader[int32](b.Context(), bytes.NewReader(file))
		if err != nil {
			b.Fatal(err)
		}
		for {
			if _, err := d.ReadFrames(dst); err != nil {
				if err != io.EOF {
					b.Fatal(err)
				}
				break
			}
		}
		_ = d.Close()
	}
}

// BenchmarkDemux reads every packet without decoding, to show the cost of
// the container alone.
func BenchmarkDemux(b *testing.B) {
	file, _ := benchFile(b)
	b.SetBytes(int64(len(file)))
	for b.Loop() {
		r := bytes.NewReader(file)
		d, err := aiff.Container{}.NewDemuxer(b.Context(), media.Input{Reader: r, At: r, Size: int64(len(file))}, media.DemuxOptions{})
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

func BenchmarkEncodeNew(b *testing.B) {
	file, in := benchFile(b)
	b.SetBytes(int64(len(file)))
	for b.Loop() {
		if err := newEncode(b.Context(), io.Discard, aiff.Container{}, "pcm-s16be", benchFormat, in, media.WithFrameCount(benchFrames)); err != nil {
			b.Fatal(err)
		}
	}
}
