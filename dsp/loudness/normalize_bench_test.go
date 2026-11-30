package loudness_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/loudness"
)

func BenchmarkNormalizeBuffer(b *testing.B) {
	for _, frames := range []int{8, 32, 576, 960, 1024, 1152, 4096} {
		b.Run(fmt.Sprintf("float32/%d", frames), func(b *testing.B) {
			benchNormalize[float32](b, frames, floatFormat(48000, 32, audio.StereoLayout), 0.25)
		})
		b.Run(fmt.Sprintf("float64/%d", frames), func(b *testing.B) {
			benchNormalize[float64](b, frames, floatFormat(48000, 64, audio.StereoLayout), 0.25)
		})
		b.Run(fmt.Sprintf("int16/%d", frames), func(b *testing.B) {
			format := audio.Format{
				RateHz:   48000,
				Layout:   audio.StereoLayout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
			}
			benchNormalize[int16](b, frames, format, 4000)
		})
		b.Run(fmt.Sprintf("int24/%d", frames), func(b *testing.B) {
			format := audio.Format{
				RateHz:   48000,
				Layout:   audio.StereoLayout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24},
			}
			benchNormalize[int32](b, frames, format, 1000000)
		})
	}
}

func benchNormalize[T audio.Sample](b *testing.B, frames int, format audio.Format, sample T) {
	b.Helper()
	data := make([]T, 2*frames)
	for i := range data {
		data[i] = sample
	}
	buf := audio.Buffer[T]{data[:frames], data[frames:]}
	ref := loudness.Measurement{
		IntegratedLUFS: -20,
		TruePeakDBTP:   -20,
		HasIntegrated:  true,
	}
	targets := [2]loudness.Target{
		{LUFS: -20 + 20*math.Log10(2), PeakCeilingDBTP: -1},
		{LUFS: -20 - 20*math.Log10(2), PeakCeilingDBTP: -1},
	}
	b.SetBytes(int64(len(data) * (buf.BitsPerSample() / 8)))
	b.ReportAllocs()
	var turn int
	for b.Loop() {
		// Alternate reciprocal gains to keep data away from underflow and clipping.
		if err := loudness.NormalizeBuffer(buf, format, ref, targets[turn]); err != nil {
			b.Fatal(err)
		}
		turn ^= 1
	}
}
