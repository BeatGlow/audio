package wave_test

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/wave"
)

// The benchmarks run ten seconds of audio through the container with the real
// media/codec/pcm.

type benchCase struct {
	name   string
	format audio.Format
	frames int
}

var benchCases = []benchCase{
	{"s16 stereo 44.1k", fmtOf(44100, audio.StereoLayout, audio.SignedPCM, 16), 441000},
	{"s24 5.1 48k", fmtOf(48000, audio.Surround51Layout, audio.SignedPCM, 24), 480000},
	{"s24 stereo 48k", fmtOf(48000, audio.StereoLayout, audio.SignedPCM, 24), 480000},
	{"s32 stereo 48k", fmtOf(48000, audio.StereoLayout, audio.SignedPCM, 32), 480000},
	{"s16 5.1 48k", fmtOf(48000, audio.Surround51Layout, audio.SignedPCM, 16), 480000},
	{"s24 mono 48k", fmtOf(48000, audio.Layout{audio.FrontCenter}, audio.SignedPCM, 24), 480000},
}

func benchFile(b *testing.B, c benchCase) []byte {
	b.Helper()
	var out memFile
	codec, _ := (wave.Container{}).CodecFor(c.format.Encoding)
	enc, _ := media.LookupCodec(codec)
	w, err := media.NewWriter[int32](b.Context(), &out, wave.Container{}, enc.(media.EncodeCodec), c.format)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := w.WriteFrames(planes[int32](c.format, c.frames, 3)); err != nil {
		b.Fatal(err)
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
	return out.buf
}

func BenchmarkDecode(b *testing.B) {
	for _, c := range benchCases {
		data := benchFile(b, c)
		read := func(b *testing.B, open func(r io.Reader) (source[int32], error)) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				src, err := open(bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				var frames int
				for {
					blk, err := src.(interface {
						NextBlock() (audio.Buffer[int32], error)
					}).NextBlock()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
					frames += blk.Frames()
				}
				if frames != c.frames {
					b.Fatalf("%d frames, want %d", frames, c.frames)
				}
				_ = src.Close()
			}
		}
		b.Run(c.name+"/new", func(b *testing.B) {
			read(b, func(r io.Reader) (source[int32], error) { return openNew[int32](b.Context(), r) })
		})
	}
}

func BenchmarkDemuxOnly(b *testing.B) {
	for _, c := range benchCases {
		data := benchFile(b, c)
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				d, err := (wave.Container{}).NewDemuxer(b.Context(), randomInput(data), media.DemuxOptions{})
				if err != nil {
					b.Fatal(err)
				}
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

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkEncode(b *testing.B) {
	for _, c := range benchCases {
		data := planes[int32](c.format, c.frames, 4)
		codec, _ := (wave.Container{}).CodecFor(c.format.Encoding)
		enc, _ := media.LookupCodec(codec)
		feed := func(b *testing.B, w interface {
			WriteFrames(audio.Buffer[int32]) (int, error)
			Close() error
		}) {
			chunk := make(audio.Buffer[int32], len(data))
			for at := 0; at < c.frames; at += 4096 {
				end := min(at+4096, c.frames)
				for ch := range data {
					chunk[ch] = data[ch][at:end]
				}
				if _, err := w.WriteFrames(chunk); err != nil {
					b.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				b.Fatal(err)
			}
		}
		size := int64(c.frames * len(c.format.Layout) * (c.format.Encoding.Bits + 7) / 8)
		b.Run(c.name+"/new", func(b *testing.B) {
			b.SetBytes(size)
			b.ReportAllocs()
			for b.Loop() {
				w, err := media.NewWriter[int32](b.Context(), discard{}, wave.Container{}, enc.(media.EncodeCodec), c.format, media.WithFrameCount(int64(c.frames)))
				if err != nil {
					b.Fatal(err)
				}
				feed(b, w)
			}
		})
	}
}
