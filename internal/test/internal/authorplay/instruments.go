package authorplay

import (
	"context"
	"math"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/synth"
)

const clipRate = 12000

const (
	leadFM = iota
	pluck
	bass
	forward
	pingPong
	sustain
	kick808
	kick909
	bed
	instrumentCount
)

func makeBank(ctx context.Context, path string, root float64) ([instrumentCount]synth.Instrument[float32], error) {
	var bank [instrumentCount]synth.Instrument[float32]
	bank[leadFM] = synth.FM[float32]{
		CarrierRatio:    1,
		ModulatorRatio:  2,
		ModulationIndex: .79,
		Envelope: synth.ADSR{
			Attack:  7 * time.Millisecond,
			Decay:   75 * time.Millisecond,
			Sustain: .68,
			Release: 32 * time.Millisecond,
		},
	}
	bank[pluck] = synth.FM[float32]{
		CarrierRatio:    1,
		ModulatorRatio:  3,
		ModulationIndex: 1.2,
		Envelope: synth.ADSR{
			Attack:  3 * time.Millisecond,
			Decay:   44 * time.Millisecond,
			Sustain: 0,
			Release: 24 * time.Millisecond,
		},
	}
	bank[bass] = synth.Sine[float32]{}

	format := audio.Format{
		RateHz: clipRate,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	loopClip := make([]float32, 4800)
	for i := range loopClip {
		cycle := float64(i) * 2 * math.Pi / 60
		x := math.Sin(cycle)
		texture := .82 + .18*math.Cos(float64(i-600)*2*math.Pi/900)
		tail := min(1, float64(len(loopClip)-1-i)/180)
		loopClip[i] = float32(.45 * (math.Cos(cycle) + .12*x*x*x) * texture * tail)
	}
	config := synth.PCMInstrumentConfig[float32]{
		Samples: audio.Buffer[float32]{loopClip},
		Format:  format,
		RootHz:  200,
		Envelope: synth.ADSR{
			Attack:  8 * time.Millisecond,
			Decay:   55 * time.Millisecond,
			Sustain: .8,
			Release: 30 * time.Millisecond,
		},
		Loop: &synth.SampleLoop{
			StartFrame: 600,
			EndFrame:   1500,
			Mode:       synth.LoopForward,
		},
	}
	var err error
	if path != "" {
		bank[forward], err = synth.LoadPCMInstrument[float32](ctx, path, synth.PCMFileOptions{
			RootHz:   root,
			Envelope: config.Envelope,
		})
	} else {
		bank[forward], err = synth.NewPCMInstrument[float32](config)
	}
	if err != nil {
		return bank, err
	}
	loop := config.Loop
	config.Loop = &synth.SampleLoop{
		StartFrame: 600,
		EndFrame:   1501,
		Mode:       synth.LoopPingPong,
	}
	config.PanEnvelope = synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: -.18,
		}, {
			Tick:  4,
			Value: .18,
		}, {
			Tick:  8,
			Value: -.18,
		}},
		Loop: &synth.EnvelopeLoop{
			StartTick: 0,
			EndTick:   8,
		},
	}
	config.PitchEnvelope = synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: 0,
		}, {
			Tick:  3,
			Value: .10,
		}, {
			Tick:  7,
			Value: -.10,
		}, {
			Tick:  11,
			Value: 0,
		}},
		Loop: &synth.EnvelopeLoop{
			StartTick: 0,
			EndTick:   11,
		},
	}
	bank[pingPong], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return bank, err
	}
	config.PanEnvelope, config.PitchEnvelope = nil, nil
	config.Loop, config.SustainLoop = nil, loop
	config.Envelope = synth.ADSR{
		Attack:  110 * time.Millisecond,
		Decay:   55 * time.Millisecond,
		Sustain: .78,
		Release: 130 * time.Millisecond,
	}
	bank[sustain], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return bank, err
	}
	kicks, err := demoplay.Kicks()
	if err != nil {
		return bank, err
	}
	bank[kick808], bank[kick909] = kicks[0], kicks[1]

	tone, err := synth.NewTone[float32](format, 98, .7)
	if err != nil {
		return bank, err
	}
	samples := audio.Buffer[float32]{make([]float32, clipRate/2)}
	if _, err := tone.ReadFrames(samples); err != nil {
		return bank, err
	}
	bank[bed], err = synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples: samples,
		Format:  format,
		RootHz:  98,
		Loop: &synth.SampleLoop{
			StartFrame: 0,
			EndFrame:   int64(len(samples[0])),
		},
		Envelope: synth.ADSR{
			Attack:  20 * time.Millisecond,
			Sustain: 1,
			Release: 140 * time.Millisecond,
		},
	})
	return bank, err
}
