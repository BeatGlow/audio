package audio_test

import (
	"strconv"
	"testing"

	"github.com/BeatGlow/audio"
)

func adapterBenchBuffer[T audio.Sample](channels, frames int) audio.Buffer[T] {
	result := make(audio.Buffer[T], channels)
	for channel := range result {
		result[channel] = make([]T, frames)
	}
	return result
}

func benchmarkPCMAdapter[To, From audio.Sample](b *testing.B, source *bufferedPCM[From], adapter audio.Source[To]) {
	b.Helper()
	frames := source.samples.Samples()
	dst := adapterBenchBuffer[To](len(adapter.PCMFormat().Layout), frames)
	b.ReportAllocs()
	for b.Loop() {
		source.offset = 0
		if n, err := adapter.ReadFrames(dst); n != frames || err != nil {
			b.Fatalf("read %d frames, want %d: %v", n, frames, err)
		}
	}
}

func BenchmarkPCMEncodingAdapter(b *testing.B) {
	for _, size := range []int{256, 1024} {
		b.Run("24bit-to-float32/"+strconv.Itoa(size), func(b *testing.B) {
			source := &bufferedPCM[int32]{
				format:  monoPCM(pcmS24),
				samples: adapterBenchBuffer[int32](1, size),
			}
			for i := range source.samples[0] {
				source.samples[0][i] = int32(i*16384 - 8388608)
			}
			adapter, err := audio.ConvertSource[float32](source, pcmF32)
			if err != nil {
				b.Fatal(err)
			}
			benchmarkPCMAdapter(b, source, adapter)
		})
		b.Run("float32-to-16bit/"+strconv.Itoa(size), func(b *testing.B) {
			source := &bufferedPCM[float32]{
				format:  monoPCM(pcmF32),
				samples: adapterBenchBuffer[float32](1, size),
			}
			for i := range source.samples[0] {
				source.samples[0][i] = float32(i%256)/128 - 1
			}
			adapter, err := audio.ConvertSource[int16](source, pcmS16)
			if err != nil {
				b.Fatal(err)
			}
			benchmarkPCMAdapter(b, source, adapter)
		})
	}
}

func BenchmarkPCMChannelAdapter(b *testing.B) {
	stereo := audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
	}
	for _, size := range []int{256, 1024} {
		for _, test := range []struct {
			name   string
			input  audio.Layout
			matrix [][]float64
		}{
			{
				name:   "stereo-swap",
				input:  stereo,
				matrix: [][]float64{{0, 1}, {1, 0}},
			},
			{
				name: "six-to-stereo",
				input: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
					audio.FrontCenter,
					audio.Subwoofer,
					audio.SideLeft,
					audio.SideRight,
				},
				matrix: [][]float64{{1, 0, .707, 0, .707, 0}, {0, 1, .707, 0, 0, .707}},
			},
		} {
			b.Run(test.name+"/"+strconv.Itoa(size), func(b *testing.B) {
				source := &bufferedPCM[float32]{
					format: audio.Format{
						RateHz:   48000,
						Layout:   test.input,
						Encoding: pcmF32,
					},
					samples: adapterBenchBuffer[float32](len(test.input), size),
				}
				for ch, plane := range source.samples {
					for i := range plane {
						plane[i] = float32((i+ch)%256)/128 - 1
					}
				}
				adapter, err := audio.MapChannels(source, stereo, test.matrix)
				if err != nil {
					b.Fatal(err)
				}
				benchmarkPCMAdapter(b, source, adapter)
			})
		}
	}
}
