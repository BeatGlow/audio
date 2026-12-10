package sequencer_test

import (
	"testing"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

func BenchmarkPlayerReadFrames(b *testing.B) {
	for _, tc := range []struct {
		name        string
		tickSeconds float64
		modulate    bool
	}{
		{
			"warmed-mix",
			600,
			false,
		},
		{
			"tick-and-gain",
			.02,
			true,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			const rate = 48000
			format := sequencerFormat(rate)
			instrument, err := synth.NewPCMInstrument[float64](synth.PCMInstrumentConfig[float64]{
				Samples: audio.Buffer[float64]{{0, .3, .1, -.2, -.25, 0}},
				Format:  format,
				RootHz:  440,
				Loop: &synth.SampleLoop{
					StartFrame: 0,
					EndFrame:   6,
				},
				Envelope: synth.PointEnvelope{Points: []synth.EnvelopePoint{{
					Tick:  0,
					Value: 1,
				}}},
			})
			if err != nil {
				b.Fatal(err)
			}
			replay := replayFuncs{
				reset: func() error { return nil },
				step: func(ctx *sequencer.TickContext) error {
					if ctx.Frame() == 0 {
						if _, err := ctx.StartVoice(0, 1, testTrigger(.2), sequencer.CutPrior); err != nil {
							return err
						}
						_, err := ctx.StartVoice(
							1,
							2,
							synth.Trigger{
								Pitch: synth.Pitch{
									Kind:  synth.PitchHz,
									Value: 440,
								},
								Gain: .2,
							},
							sequencer.CutPrior,
						)
						return err
					}
					if tc.modulate {
						voice, ok := ctx.ForegroundVoice(1)
						if ok {
							gain := .2 + .1*float64(ctx.Position().Row%2)
							return ctx.Emit(voice, synth.SetGainAt(ctx.Frame(), gain))
						}
					}
					return nil
				},
			}
			player, err := sequencer.NewReplayPlayer(format, replay, sequencer.ReplayConfig[float64]{
				Channels:   2,
				VoiceLimit: 2,
				OrderRows:  []int{1 << 28},
				InitialTiming: sequencer.TickTiming{
					SecondsPerTick: tc.tickSeconds,
					TicksPerRow:    1,
				},
				Instruments: map[sequencer.InstrumentID]synth.Instrument[float64]{
					1: instrument,
					2: synth.FM[float64]{
						CarrierRatio:    1,
						ModulatorRatio:  2,
						ModulationIndex: .75,
						Envelope: synth.ADSR{
							Attack:  5 * time.Millisecond,
							Sustain: .75,
						},
					},
				},
			})
			if err != nil {
				b.Fatal(err)
			}
			block := audio.Buffer[float64]{make([]float64, player.PreferredBlockFrames())}
			for range 8 {
				if _, err := player.ReadFrames(block); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := player.ReadFrames(block); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
