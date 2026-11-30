package waveform_test

import (
	"math/rand/v2"
	"testing"

	"github.com/BeatGlow/audio/internal/alac"
)

func BenchmarkALACPacketEncoder(b *testing.B) {
	for _, tc := range []struct {
		name            string
		channels, depth int
		noise           bool
	}{
		{name: "stereo16", channels: 2, depth: 16},
		{name: "stereo24", channels: 2, depth: 24},
		{name: "surround24", channels: 6, depth: 24},
		{name: "noise32", channels: 2, depth: 32, noise: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			pcm := alacTestSamples(tc.channels, alac.FramesPerPacket, tc.depth)
			if tc.noise {
				gen := rand.New(rand.NewPCG(0, 1))
				for _, plane := range pcm {
					for i := range plane {
						plane[i] = int32(gen.Uint32())
					}
				}
			}
			e := new(alac.PacketEncoder)
			b.SetBytes(int64(tc.channels * tc.depth / 8 * alac.FramesPerPacket))
			b.ReportAllocs()
			first := e.Encode(pcm, tc.depth)
			for b.Loop() {
				e.Encode(pcm, tc.depth)
			}
			b.ReportMetric(float64(len(first)), "packet-B")
		})
	}
}
