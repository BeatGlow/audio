package audio_test

import (
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/pcm"
)

type benchmarkPCMSource[T audio.Sample] struct {
	format    pcm.Format
	remaining int
}

func (s *benchmarkPCMSource[T]) PCMFormat() pcm.Format { return s.format }
func (s *benchmarkPCMSource[T]) ReadFrames(dst pcm.Buffer[T]) (int, error) {
	n := min(s.remaining, dst.Samples())
	for _, plane := range dst {
		for i := range plane[:n] {
			plane[i] = 1
		}
	}
	s.remaining -= n
	if s.remaining == 0 {
		return n, io.EOF
	}
	return n, nil
}

type benchmarkPCMSink[T audio.Sample] struct {
	format pcm.Format
	frames int
}

func (s *benchmarkPCMSink[T]) PCMFormat() pcm.Format { return s.format }
func (s *benchmarkPCMSink[T]) WriteFrames(src pcm.Buffer[T]) (int, error) {
	n := src.Samples()
	s.frames += n
	return n, nil
}

func BenchmarkMixerStereo256(b *testing.B) {
	b.Run("float32", func(b *testing.B) {
		benchmarkMixer[float32](b, pcm.Encoding{Kind: pcm.FloatPCM, Bits: 32})
	})
	b.Run("signed24", func(b *testing.B) {
		benchmarkMixer[int32](b, pcm.Encoding{Kind: pcm.SignedPCM, Bits: 24})
	})
}

func benchmarkMixer[T audio.Sample](b *testing.B, encoding pcm.Encoding) {
	format := pcm.Format{
		RateHz: 48000, Layout: pcm.ChannelLayout{pcm.FrontLeft, pcm.FrontRight},
		Encoding: encoding,
	}
	sink := &benchmarkPCMSink[T]{format: format}
	sources := make([]pcm.Source[T], 4)
	for i := range sources {
		sources[i] = &benchmarkPCMSource[T]{format: format, remaining: 256 * b.N}
	}
	mixer, err := audio.NewMixer(sink, sources...)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	if err := mixer.Run(b.Context()); err != nil {
		b.Fatal(err)
	}
	b.StopTimer()
	if sink.frames != 256*b.N {
		b.Fatalf("mixed %d frames, want %d", sink.frames, 256*b.N)
	}
}
