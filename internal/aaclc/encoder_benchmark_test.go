package aaclc_test

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/aaclc"
)

func BenchmarkEncoder(b *testing.B) {
	const rate = 48000
	for _, test := range []struct {
		name     string
		channels int
		wideband bool
		silence  bool
	}{
		{name: "mono_tone", channels: 1},
		{name: "stereo_tone", channels: 2},
		{name: "stereo_wideband", channels: 2, wideband: true},
		{name: "stereo_silence", channels: 2, silence: true},
	} {
		b.Run(test.name, func(b *testing.B) {
			pcm := encoderBenchmarkPCM(rate, test.channels, test.wideband)
			if test.silence {
				for _, block := range pcm {
					for _, plane := range block {
						clear(plane)
					}
				}
			}
			encoder, err := aaclc.NewEncoder(rate, test.channels, 0)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(int64(aaclc.SamplesPerFrame * test.channels * 4))
			frame := 0
			for b.Loop() {
				encoder.Encode(pcm[frame])
				frame = (frame + 1) % len(pcm)
			}
		})
	}
}

func encoderBenchmarkPCM(rate, channels int, wideband bool) [16]audio.Buffer[float32] {
	var blocks [16]audio.Buffer[float32]
	random := uint32(1812433253)
	for i := range blocks {
		blocks[i] = make(audio.Buffer[float32], channels)
		for ch := range channels {
			plane := make([]float32, aaclc.SamplesPerFrame)
			for k := range plane {
				sample := i*aaclc.SamplesPerFrame + k
				phase := 2 * math.Pi * float64(sample*(440+317*ch)) / float64(rate)
				plane[k] = float32(0.35 * math.Sin(phase))
				if wideband {
					random = 1664525*random + 1013904223
					plane[k] += float32(int32(random)) * (0.25 / (1 << 31))
				}
			}
			blocks[i][ch] = plane
		}
	}
	return blocks
}
