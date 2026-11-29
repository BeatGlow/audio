package synth_test

import (
	"slices"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

func TestPCMFirstPassUsesItsOwnBoundaryBeforeLooping(t *testing.T) {
	format := audio.Format{
		RateHz: 44100,
		Layout: audio.Layout{audio.Mono},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 64,
		},
	}
	for _, tc := range []struct {
		name string
		loop *synth.SampleLoop
		end  int64
		want []float64
	}{
		{
			"first pass extends beyond the loop",
			&synth.SampleLoop{
				StartFrame: 1,
				EndFrame:   3,
			},
			5,
			[]float64{0, .1, .2, .3, .4, .1, .2, .1},
		},
		{
			"shortened one-shot",
			nil,
			2,
			[]float64{0, .1, 0, 0},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instrument, err := synth.NewPCMInstrument[float64](synth.PCMInstrumentConfig[float64]{
				Samples: audio.Buffer[float64]{{0, .1, .2, .3, .4, .5}},
				Format:  format,
				RootHz:  440,
				Loop:    tc.loop,
			})
			if err != nil {
				t.Fatal(err)
			}
			voice, err := instrument.NewVoice(format)
			if err != nil {
				t.Fatal(err)
			}
			events := []synth.VoiceEvent{
				synth.TriggerAt(0, synth.Pitch{
					Kind:  synth.PitchSampleStep,
					Value: 1,
				}, 1, 0),
				{
					Frame:   0,
					Control: synth.PCMFirstPass{EndSourceFrame: tc.end},
				},
			}
			for _, event := range events {
				if err := voice.Schedule(event); err != nil {
					t.Fatal(err)
				}
			}
			got := make([]float64, len(tc.want))
			if n, err := voice.ReadFrames(audio.Buffer[float64]{got}); n != len(tc.want) || err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("first-pass PCM %v (%d frames, %v), want %v", got, n, err, tc.want)
			}
		})
	}
}
