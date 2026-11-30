package loudness_test

import (
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/dsp/loudness"
)

func BenchmarkMeasure(b *testing.B) {
	for _, rate := range []int{48000, 96000} {
		b.Run(fmt.Sprintf("stereo/%d", rate), func(b *testing.B) {
			src := pcmSource[float32]{
				format: floatFormat(rate, 32, audio.StereoLayout),
				planes: audio.Buffer[float32]{
					sine(rate, rate, 997, 0.25, 0),
					sine(rate, rate, 12001, 0.5, 0.3),
				},
				chunk: 1024,
			}
			ctx := b.Context()
			b.SetBytes(int64(2 * rate * 4))
			b.ReportAllocs()
			for b.Loop() {
				src.offset = 0
				if _, err := loudness.Measure(ctx, &src); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
