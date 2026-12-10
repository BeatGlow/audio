package main

import (
	"context"
	"math"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

const clipRate = 12000

const (
	instOneShot sequencer.InstrumentID = iota + 1
	instAttack
	instForward
	instPingPong
	instSustain
	instSine
	inst808
	inst909
	instBed
	instIntroLead
)

func keyHz(key int) float64 { return 440 * math.Exp2(float64(key-69)/12) }

func makeInstruments(ctx context.Context, path string, root float64) (map[sequencer.InstrumentID]synth.Instrument[float32], error) {
	format := audio.Format{
		RateHz: clipRate,
		Layout: audio.MonoLayout,
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	clip, loopClip := make([]float32, 4800), make([]float32, 4800)
	for i := range clip {
		t := float64(i) / clipRate
		edge := min(1, float64(len(clip)-1-i)/150)
		phase := 2 * math.Pi * 220 * t
		clip[i] = float32(.4 * (math.Sin(phase) + .17*math.Sin(2*phase)) * (1 - 2.4*t) * edge)
		cycle := float64(i) * 2 * math.Pi / 60
		sine := math.Sin(cycle)
		texture := .8 + .2*math.Cos(float64(i-600)*2*math.Pi/900)
		loopClip[i] = float32(.36 * (math.Cos(cycle) + .16*sine*sine*sine) * texture * edge)
	}
	bank := map[sequencer.InstrumentID]synth.Instrument[float32]{instSine: synth.Sine[float32]{}}
	config := synth.PCMInstrumentConfig[float32]{
		Samples: audio.Buffer[float32]{clip},
		Format:  format,
		RootHz:  220,
	}
	var err error
	if path != "" {
		bank[instOneShot], err = synth.LoadPCMInstrument[float32](ctx, path, synth.PCMFileOptions{
			RootHz: root,
			Envelope: synth.ADSR{
				Attack:  6 * time.Millisecond,
				Sustain: 1,
				Release: 45 * time.Millisecond,
			},
		})
	} else {
		bank[instOneShot], err = synth.NewPCMInstrument[float32](config)
	}
	if err != nil {
		return nil, err
	}

	config.Envelope = synth.ADSR{
		Attack:  5 * time.Millisecond,
		Sustain: 1,
		Release: 20 * time.Millisecond,
	}
	bank[instIntroLead], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return nil, err
	}
	config.Envelope = synth.ADSR{
		Attack:  260 * time.Millisecond,
		Sustain: 1,
		Release: 170 * time.Millisecond,
	}
	bank[instAttack], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return nil, err
	}
	config.Samples, config.RootHz = audio.Buffer[float32]{loopClip}, 200
	config.Envelope = synth.ADSR{
		Attack:  8 * time.Millisecond,
		Decay:   45 * time.Millisecond,
		Sustain: .79,
		Release: 90 * time.Millisecond,
	}
	forward := &synth.SampleLoop{
		StartFrame: 600,
		EndFrame:   1500,
		Mode:       synth.LoopForward,
	}
	config.Loop = forward
	bank[instForward], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return nil, err
	}

	config.Loop = &synth.SampleLoop{
		StartFrame: 600,
		EndFrame:   1501,
		Mode:       synth.LoopPingPong,
	}
	config.Envelope = synth.ADSR{
		Attack:  10 * time.Millisecond,
		Sustain: .84,
		Release: 140 * time.Millisecond,
	}
	config.PanEnvelope = panSlew{synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: -.34,
		}, {
			Tick:  1,
			Value: -.13,
		}, {
			Tick:  2,
			Value: .12,
		}, {
			Tick:  3,
			Value: .34,
		}},
		Loop: &synth.EnvelopeLoop{
			StartTick: 0,
			EndTick:   3,
		},
	}}
	config.PitchEnvelope = synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: 0,
		}, {
			Tick:  1,
			Value: .16,
		}, {
			Tick:  3,
			Value: -.16,
		}},
		Loop: &synth.EnvelopeLoop{
			StartTick: 0,
			EndTick:   3,
		},
	}
	bank[instPingPong], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return nil, err
	}

	config.PanEnvelope, config.PitchEnvelope = nil, nil
	config.Loop, config.SustainLoop = nil, forward
	config.Envelope = synth.ADSR{
		Attack:  8 * time.Millisecond,
		Decay:   55 * time.Millisecond,
		Sustain: .82,
		Release: 210 * time.Millisecond,
	}
	bank[instSustain], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return nil, err
	}
	kicks, err := demoplay.Kicks()
	if err != nil {
		return nil, err
	}
	bank[inst808], bank[inst909] = kicks[0], kicks[1]

	tone, err := synth.NewTone[float32](format, 98, .7)
	if err != nil {
		return nil, err
	}
	bed := audio.Buffer[float32]{make([]float32, clipRate/2)}
	if _, err := tone.ReadFrames(bed); err != nil {
		return nil, err
	}
	bank[instBed], err = synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples: bed,
		Format:  format,
		RootHz:  98,
		Envelope: synth.ADSR{
			Attack:  20 * time.Millisecond,
			Sustain: 1,
			Release: 160 * time.Millisecond,
		},
		Loop: &synth.SampleLoop{
			StartFrame: 0,
			EndFrame:   int64(len(bed[0])),
		},
	})
	if err != nil {
		return nil, err
	}
	return bank, nil
}
