package caf_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/caf"
)

// benchFile writes ten seconds of the signal the tests use.
func benchFile(b *testing.B, c muxCase) []byte {
	b.Helper()
	c.frames = 10 * c.rate
	var f memFile
	writeCase(b, c, &f)
	return f.buf
}

var benchCases = map[string]muxCase{
	"alac-24-stereo":   {"alac", audio.SignedPCM, 24, audio.StereoLayout, 48000, 0, false},
	"alac-16-stereo":   {"alac", audio.SignedPCM, 16, audio.StereoLayout, 44100, 0, false},
	"alac-24-5.1":      {"alac", audio.SignedPCM, 24, audio.Surround51Layout, 48000, 0, false},
	"pcm-s24be-5.1":    {"pcm-s24be", audio.SignedPCM, 24, audio.Surround51Layout, 48000, 0, false},
	"pcm-s16le-stereo": {"pcm-s16le", audio.SignedPCM, 16, audio.StereoLayout, 44100, 0, false},
	"pcm-f32le-stereo": {"pcm-f32le", audio.FloatPCM, 32, audio.StereoLayout, 44100, 0, false},
}

// BenchmarkDemux reads every packet and nothing else: the share of the
// container in a decode.
func BenchmarkDemux(b *testing.B) {
	for name, c := range benchCases {
		file := benchFile(b, c)
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(file)))
			b.ReportAllocs()
			for b.Loop() {
				r := bytes.NewReader(file)
				d, err := caf.Container{}.NewDemuxer(b.Context(), media.Input{Reader: r, At: r, Size: int64(len(file))}, media.DemuxOptions{})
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
				_ = d.Close()
			}
		})
	}
}

// BenchmarkRead decodes the whole file through the reader.
func BenchmarkRead(b *testing.B) {
	for name, c := range benchCases {
		file := benchFile(b, c)
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(file)))
			b.ReportAllocs()
			for b.Loop() {
				switch c.kind {
				case audio.FloatPCM:
					r, err := media.NewReader[float32](b.Context(), bytes.NewReader(file))
					if err != nil {
						b.Fatal(err)
					}
					for {
						if _, err := r.NextBlock(); err != nil {
							break
						}
					}
					_ = r.Close()
				default:
					r, err := media.NewReader[int32](b.Context(), bytes.NewReader(file))
					if err != nil {
						b.Fatal(err)
					}
					for {
						if _, err := r.NextBlock(); err != nil {
							break
						}
					}
					_ = r.Close()
				}
			}
		})
	}
}

// BenchmarkWrite encodes ten seconds into a seekable destination.
func BenchmarkWrite(b *testing.B) {
	for name, c := range benchCases {
		c.frames = 10 * c.rate
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			var in audio.Buffer[int32]
			var inf audio.Buffer[float32]
			if c.kind == audio.FloatPCM {
				inf = signal[float32](c.format(), c.frames)
			} else {
				in = signal[int32](c.format(), c.frames)
			}
			b.ResetTimer()
			for b.Loop() {
				var f memFile
				var err error
				if c.kind == audio.FloatPCM {
					err = writeAll(b.Context(), &f, c.codec, c.format(), inf)
				} else {
					err = writeAll(b.Context(), &f, c.codec, c.format(), in)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
