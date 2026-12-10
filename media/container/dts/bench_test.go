package dts_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// The benchmarks compare what the container costs, which is reading and
// framing the units, with the whole read through the decoder.

var benchFiles = []struct{ name, path string }{
	{"core-stereo", ownDir + "stereo-core.dts"},
	{"xll-51", refDir + "xll-51.dts"},
	{"xll-71", refDir + "xll-71-residual.dts"},
}

func BenchmarkDemux(b *testing.B) {
	for _, f := range benchFiles {
		data := readFile(b, f.path)
		b.Run(f.name, func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				d := openDemuxer(b, data)
				for {
					if _, err := d.ReadPacket(); err != nil {
						if err != io.EOF {
							b.Fatal(err)
						}
						break
					}
				}
			}
		})
	}
}

func BenchmarkDecode(b *testing.B) {
	for _, f := range benchFiles {
		data := readFile(b, f.path)
		b.Run(f.name, func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				r, err := media.NewReader[int32](b.Context(), bytes.NewReader(data))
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
}

func BenchmarkFrameCount(b *testing.B) {
	data := readFile(b, ownDir+"stereo-core.dts")
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		d := openDemuxer(b, data)
		if _, ok := d.(media.StreamLengther).StreamLength(0); !ok {
			b.Fatal("no count")
		}
	}
}
