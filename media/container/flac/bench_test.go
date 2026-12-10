package flac_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
)

// The benchmarks use ten seconds of 44.1 kHz stereo and the real codec. The
// encoder writes fixed predictors only, so a second file made by the
// reference encoder, with linear prediction, is used when flac is installed.

const benchFrames = 441000

var benchFormat = signedFormat(44100, audio.StereoLayout, 16)

func benchSignal(b *testing.B) audio.Buffer[int32] {
	b.Helper()
	return signal(benchFormat, benchFrames)
}

func benchFiles(b *testing.B) map[string][]byte {
	b.Helper()
	in := benchSignal(b)
	m := &memFile{}
	if err := newEncode(b.Context(), m, benchFormat, in, media.WithFrameCount(benchFrames)); err != nil {
		b.Fatal(err)
	}
	files := map[string][]byte{"ours": m.buf}
	if _, err := lookFlac(); err == nil {
		files["reference"] = referenceEncode(b, benchFormat, in, "-5")
	}
	return files
}

func decodeBench(b *testing.B, open func([]byte) (audio.Source[int32], error)) {
	for name, file := range benchFiles(b) {
		b.Run(name, func(b *testing.B) {
			dst := audio.Buffer[int32]{make([]int32, 4096), make([]int32, 4096)}
			b.SetBytes(int64(len(file)))
			for b.Loop() {
				d, err := open(file)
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
				_ = d.(io.Closer).Close()
			}
		})
	}
}

func BenchmarkDecodeNew(b *testing.B) {
	decodeBench(b, func(file []byte) (audio.Source[int32], error) {
		return media.NewReader[int32](b.Context(), bytes.NewReader(file))
	})
}

func BenchmarkDecodeForwardNew(b *testing.B) {
	decodeBench(b, func(file []byte) (audio.Source[int32], error) {
		return media.NewReader[int32](b.Context(), forwardOnly(file))
	})
}

// BenchmarkDemux reads every packet without decoding, to show the cost of
// splitting frames.
func BenchmarkDemux(b *testing.B) {
	for name, file := range benchFiles(b) {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(file)))
			for b.Loop() {
				r := bytes.NewReader(file)
				d, err := flac.Container{}.NewDemuxer(b.Context(), media.Input{Reader: r, At: r, Size: int64(len(file))}, media.DemuxOptions{})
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
		})
	}
}

func BenchmarkSeek(b *testing.B) {
	files := benchFiles(b)
	for _, withTable := range []bool{false, true} {
		name := "index"
		file := files["ours"]
		if withTable {
			name = "table"
			file = withSeekTable(b, file, tablePoints(splitFrames(b, file), 10))
		}
		b.Run(name, func(b *testing.B) {
			r, err := media.NewReader[int32](b.Context(), bytes.NewReader(file))
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			seeker := r.(audio.FrameSeeker)
			dst := audio.Buffer[int32]{make([]int32, 100), make([]int32, 100)}
			at := int64(0)
			for b.Loop() {
				at = (at + 123457) % (benchFrames - 100)
				if err := seeker.SeekFrame(at); err != nil {
					b.Fatal(err)
				}
				if _, err := r.ReadFrames(dst); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkEncodeNew(b *testing.B) {
	in := benchSignal(b)
	b.SetBytes(int64(benchFrames * 4))
	for b.Loop() {
		if err := newEncode(b.Context(), &memFile{}, benchFormat, in, media.WithFrameCount(benchFrames)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeForwardNew(b *testing.B) {
	in := benchSignal(b)
	b.SetBytes(int64(benchFrames * 4))
	for b.Loop() {
		if err := newEncode(b.Context(), struct{ io.Writer }{io.Discard}, benchFormat, in, media.WithFrameCount(benchFrames)); err != nil {
			b.Fatal(err)
		}
	}
}
