package demoplay

import (
	"math"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

const kickRate = 12000

// Kicks creates the two original one-shot demo clips, in 808 and 909 order.
func Kicks() ([2]*synth.PCMInstrument[float32, int16], error) {
	var result [2]*synth.PCMInstrument[float32, int16]
	kick808, err := kickInstrument(kickSound{
		ms:        380,
		bodyHz:    49,
		sweepHz:   90,
		sweepTime: .022,
		decay:     .14,
		transient: .055,
	}, nil)
	if err != nil {
		return result, err
	}
	kick909, err := kickInstrument(kickSound{
		ms:        260,
		bodyHz:    59,
		sweepHz:   145,
		sweepTime: .013,
		decay:     .068,
		transient: .24,
	}, synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: 1,
		}, {
			Tick:  4,
			Value: .85,
		}},
	})
	if err != nil {
		return result, err
	}
	return [2]*synth.PCMInstrument[float32, int16]{kick808, kick909}, nil
}

type kickSound struct {
	ms                                           int
	bodyHz, sweepHz, sweepTime, decay, transient float64
}

// kickInstrument synthesizes a clip once. Playback goes through the same
// PCM instrument, output-rate conversion, and frame scheduling as the melody.
func kickInstrument(sound kickSound, volume synth.Envelope) (*synth.PCMInstrument[float32, int16], error) {
	samples := make([]int16, sound.ms*kickRate/1000)
	phase := 0.0
	for i := range samples {
		t := float64(i) / kickRate
		phase += 2 * math.Pi * (sound.bodyHz + sound.sweepHz*math.Exp(-t/sound.sweepTime)) / kickRate
		attack := 1 - math.Exp(-t/.001)
		tail := min(1, float64(len(samples)-1-i)/(kickRate/80))
		body := .75 * math.Exp(-t/sound.decay) * math.Sin(phase)
		click := sound.transient * math.Exp(-t/.007) * math.Sin(2*math.Pi*1450*t)
		samples[i] = int16(math.Round(32767 * attack * tail * (body + click)))
	}
	return synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[int16]{
		Samples:  audio.Buffer[int16]{samples},
		RootHz:   sound.bodyHz,
		Envelope: volume,
		Format: audio.Format{
			RateHz: kickRate,
			Layout: audio.MonoLayout,
			Encoding: audio.Encoding{
				Kind: audio.SignedPCM,
				Bits: 16,
			},
		},
	})
}
