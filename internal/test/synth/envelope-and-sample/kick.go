package main

import (
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

type kickSound struct {
	ms                                           int
	bodyHz, sweepHz, sweepTime, decay, transient float64
}

// kickInstrument synthesizes a clip once. Playback goes through the same
// PCM instrument, output-rate conversion, and frame scheduling as the melody.
func kickInstrument(sound kickSound, volume synth.Envelope) (*synth.PCMInstrument[float32, int16], error) {
	samples := make([]int16, sound.ms*clipRate/1000)
	phase := 0.0
	for i := range samples {
		t := float64(i) / clipRate
		phase += 2 * math.Pi * (sound.bodyHz + sound.sweepHz*math.Exp(-t/sound.sweepTime)) / clipRate
		attack := 1 - math.Exp(-t/.001)
		tail := min(1, float64(len(samples)-1-i)/(clipRate/80))
		body := .75 * math.Exp(-t/sound.decay) * math.Sin(phase)
		click := sound.transient * math.Exp(-t/.007) * math.Sin(2*math.Pi*1450*t)
		samples[i] = int16(math.Round(32767 * attack * tail * (body + click)))
	}
	return synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[int16]{
		Samples: audio.Buffer[int16]{samples}, RootHz: sound.bodyHz, Envelope: volume,
		Format: audio.PCMFormat{
			RateHz: clipRate, Layout: audio.ChannelLayout{audio.Mono},
			Encoding: audio.PCMEncoding{Kind: audio.SignedPCM, Bits: 16},
		},
	})
}
