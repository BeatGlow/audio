package mp3_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
)

// The benchmarks run ten seconds of audio, and an ISO stream when
// BEATGLOW_MP3_ISO_DIR is set.

func benchInputs(b *testing.B) []fixture {
	inputs := []fixture{{"stereo 44.1k 128k", encoded(b, 44100, 2, 128, 441000)}}
	if dir := isoDirIfSet(); dir {
		for _, f := range isoFixtures(b) {
			if f.name == "iso/l3_10102" || f.name == "iso/l3_20245" {
				inputs = append(inputs, f)
			}
		}
	}
	return inputs
}

func BenchmarkDecode(b *testing.B) {
	for _, in := range benchInputs(b) {
		read := func(b *testing.B, open func(r io.Reader) (interface {
			NextBlock() (audio.Buffer[float32], error)
			Close() error
		}, error)) {
			b.SetBytes(int64(len(in.data)))
			b.ReportAllocs()
			var want int
			for b.Loop() {
				src, err := open(bytes.NewReader(in.data))
				if err != nil {
					b.Fatal(err)
				}
				frames := 0
				for {
					blk, err := src.NextBlock()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
					frames += blk.Frames()
				}
				if want != 0 && frames != want {
					b.Fatalf("%d frames, want %d", frames, want)
				}
				want = frames
				_ = src.Close()
			}
		}
		type blocks = interface {
			NextBlock() (audio.Buffer[float32], error)
			Close() error
		}
		b.Run(in.name+"/new", func(b *testing.B) {
			read(b, func(r io.Reader) (blocks, error) {
				d, err := openNewBlocks(b, r)
				return d, err
			})
		})
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkEncode(b *testing.B) {
	const frames = 441000
	format := floatFormat(44100, 2)
	pcm := tone(2, frames, 1)
	size := int64(frames * 2 * 4)
	for _, kbps := range []int{128, 320} {
		name := map[int]string{128: "128k", 320: "320k"}[kbps]
		b.Run(name+"/new", func(b *testing.B) {
			b.SetBytes(size)
			b.ReportAllocs()
			for b.Loop() {
				if err := newEncode(b, discard{}, kbps, format, pcm, withFrames(frames)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkDemuxOnly(b *testing.B) {
	for _, in := range benchInputs(b) {
		b.Run(in.name, func(b *testing.B) {
			b.SetBytes(int64(len(in.data)))
			b.ReportAllocs()
			for b.Loop() {
				d := openDemuxer(b, randomInput(in.data))
				for {
					if _, err := d.ReadPacket(); err != nil {
						if errors.Is(err, io.EOF) {
							break
						}
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func BenchmarkSeek(b *testing.B) {
	in := encoded(b, 44100, 2, 128, 441000)
	r, err := openNewBlocks(b, bytes.NewReader(in))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	buf := audio.Buffer[float32]{make([]float32, 4096), make([]float32, 4096)}
	b.ReportAllocs()
	var at int64
	for b.Loop() {
		at = (at + 99991) % 400000
		if err := r.SeekFrame(at); err != nil {
			b.Fatal(err)
		}
		if _, err := r.ReadFrames(buf); err != nil {
			b.Fatal(err)
		}
	}
}
