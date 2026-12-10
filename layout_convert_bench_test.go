package audio_test

import (
	"testing"

	"github.com/BeatGlow/audio"
)

var benchLayout50 = audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.BackLeft, audio.BackRight}

var convertLayoutCases = []struct {
	name     string
	from, to audio.Layout
}{
	{"5.1-stereo", audio.Surround51Layout, audio.StereoLayout},
	{"5.0-mono", benchLayout50, audio.MonoLayout},
	{"5.1-3.0", audio.Surround51Layout, audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter}},
	{"stereo-mono", audio.StereoLayout, audio.MonoLayout},
	{"stereo-5.1", audio.StereoLayout, audio.Surround51Layout},
	{"5.1side-5.1", audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.SideLeft, audio.SideRight}, audio.Surround51Layout},
}

// BenchmarkConvertLayout reads 1024 frames per iteration through each
// downmix, for float and integer PCM.
func BenchmarkConvertLayout(b *testing.B) {
	const frames = 1024
	for _, tc := range convertLayoutCases {
		b.Run("float32/"+tc.name, func(b *testing.B) {
			benchConvertLayout(b, tc.from, tc.to, pcmF32, frames, func(i int) float32 { return float32(i%512)/256 - 1 })
		})
		b.Run("int32/"+tc.name, func(b *testing.B) {
			benchConvertLayout(b, tc.from, tc.to, pcmS24, frames, func(i int) int32 { return int32(i*16384%16777216 - 8388608) })
		})
	}
}

func benchConvertLayout[T audio.Sample](b *testing.B, from, to audio.Layout, enc audio.Encoding, frames int, value func(int) T) {
	b.Helper()
	source := &bufferedPCM[T]{
		format:  audio.Format{RateHz: 48000, Layout: from, Encoding: enc},
		samples: adapterBenchBuffer[T](len(from), frames),
	}
	for ch := range source.samples {
		for i := range source.samples[ch] {
			source.samples[ch][i] = value(i + ch*37)
		}
	}
	adapter, err := audio.ConvertLayout(source, to)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(frames * len(from) * 4))
	benchmarkPCMAdapter(b, source, adapter)
}
