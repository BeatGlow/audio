package audio_test

import (
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"
)

// BenchmarkResampleSourceStream reads one second of stereo float32 audio
// per iteration, so ns/op divided by 1e9 is the share of one core that a live
// stream needs. The core-share metric reports that quotient of wall time.
// The cpu-share metric does the same with the CPU time of the process, which
// stays accurate on a shared machine where wall time includes preemption.
func BenchmarkResampleSourceStream(b *testing.B) {
	for _, tc := range []struct{ in, out int }{
		{44_100, 192_000},
		{48_000, 192_000},
		{96_000, 192_000},
		{192_000, 44_100},
		{44_100, 48_000},
		{44_100, 384_000},
		{44_100, 768_000},
		{96_000, 384_000},
		{96_000, 768_000},
	} {
		b.Run(fmt.Sprintf("stereo_%d_to_%d", tc.in, tc.out), func(b *testing.B) {
			input := cyclingResampleInput{audio.Format{
				RateHz:   tc.in,
				Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
				Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
			}}
			source, err := audio.ResampleSource(input, tc.out)
			if err != nil {
				b.Fatal(err)
			}
			const block = 1024
			dst := audio.Buffer[float32]{make([]float32, block), make([]float32, block)}
			read := func(frames int) {
				for frames > 0 {
					n, err := source.ReadFrames(dst)
					if err != nil {
						b.Fatal(err)
					}
					frames -= n
				}
			}
			read(2 * tc.out / 10) // settle the filter and tables
			cpu := processCPUTime()
			for b.Loop() {
				read(tc.out)
			}
			b.ReportMetric(float64(b.Elapsed())/float64(b.N)/1e9, "core-share")
			if used := processCPUTime() - cpu; used > 0 {
				b.ReportMetric(float64(used)/float64(b.N)/1e9, "cpu-share")
			}
		})
	}
}
