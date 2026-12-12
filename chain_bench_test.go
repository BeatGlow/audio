package audio_test

import (
	"io"
	"testing"

	"github.com/BeatGlow/audio"
)

// benchSource generates a repeating ramp of a fixed number of frames.
type benchSource struct {
	format    audio.Format
	remaining int
	frames    int
}

func (s *benchSource) PCMFormat() audio.Format { return s.format }

func (s *benchSource) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	n := min(s.remaining, dst.Frames())
	for _, plane := range dst {
		for i := range plane[:n] {
			plane[i] = float32(i&255) / 256
		}
	}
	s.remaining -= n
	if s.remaining == 0 {
		return n, io.EOF
	}
	return n, nil
}

func benchFormat(rate int) audio.Format {
	return audio.Format{RateHz: rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
}

const benchFrames = 1 << 17

func newBenchSource(rate int) *benchSource {
	return &benchSource{format: benchFormat(rate), remaining: benchFrames, frames: benchFrames}
}

func benchDrain(b *testing.B, src audio.Source[float32]) {
	buf := audio.NewBuffer[float32](2, 1024)
	for {
		_, err := src.ReadFrames(buf)
		if err == io.EOF {
			return
		}
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkPlainSource reads the generated source directly, the baseline of
// the chain benchmarks.
func BenchmarkPlainSource(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(benchFrames * 2 * 4)
	for range b.N {
		benchDrain(b, newBenchSource(48000))
	}
}

// BenchmarkChain joins two equal-rate sources without a gap in a fixed format.
func BenchmarkChain(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(benchFrames * 2 * 4 * 2)
	for range b.N {
		c, err := audio.NewChain(audio.ChainOptions[float32]{Format: benchFormat(48000)},
			audio.Source[float32](newBenchSource(48000)), audio.Source[float32](newBenchSource(48000)))
		if err != nil {
			b.Fatal(err)
		}
		benchDrain(b, c)
	}
}

// BenchmarkChainResample joins two 44.1 kHz sources into 48 kHz.
func BenchmarkChainResample(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(benchFrames * 2 * 4 * 2)
	for range b.N {
		c, err := audio.NewChain(audio.ChainOptions[float32]{Format: benchFormat(48000)},
			audio.Source[float32](newBenchSource(44100)), audio.Source[float32](newBenchSource(44100)))
		if err != nil {
			b.Fatal(err)
		}
		benchDrain(b, c)
	}
}

// BenchmarkCrossfade overlaps two equal-format sources by 4800 frames.
func BenchmarkCrossfade(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(benchFrames * 2 * 4 * 2)
	for range b.N {
		s, err := audio.Crossfade[float32](newBenchSource(48000), newBenchSource(48000), 4800)
		if err != nil {
			b.Fatal(err)
		}
		benchDrain(b, s)
	}
}

// BenchmarkChainResampleBaseline resamples one 44.1 kHz source into 48 kHz with
// ResampleSource, the baseline of BenchmarkChainResample.
func BenchmarkChainResampleBaseline(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(benchFrames * 2 * 4)
	for range b.N {
		s, err := audio.ResampleSource[float32](newBenchSource(44100), 48000)
		if err != nil {
			b.Fatal(err)
		}
		benchDrain(b, s)
	}
}
