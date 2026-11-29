package main

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/synth"
)

type preparedInstrument struct {
	instrument synth.Instrument[float32]
	events     []synth.VoiceEvent
	ticks      []time.Duration
	offset     int64
	stepRate   int
	root       float64
}

func (p preparedInstrument) NewVoice(format audio.Format) (synth.Voice[float32], error) {
	voice, err := p.instrument.NewVoice(format)
	if err != nil {
		return nil, err
	}
	for _, event := range p.events {
		if err := voice.Schedule(event); err != nil {
			return nil, err
		}
	}
	if len(p.ticks) > 0 {
		tickVoice, ok := voice.(synth.TickVoice[float32])
		if !ok {
			return nil, errors.New("score demo instrument does not accept ticks")
		}
		for i := 1; i < len(p.ticks); i++ {
			if err := tickVoice.ScheduleTick(frameAt(p.ticks[i-1], format), frameAt(p.ticks[i], format)); err != nil {
				return nil, err
			}
		}
	}
	if p.offset == 0 && p.stepRate == 0 {
		return voice, nil
	}
	var stepRatio float64
	if p.stepRate > 0 {
		stepRatio = float64(p.stepRate) / float64(format.RateHz) / p.root
	}
	return scoreVoice{
		Voice:     voice,
		offset:    p.offset,
		stepRatio: stepRatio,
	}, nil
}

type scoreVoice struct {
	synth.Voice[float32]
	offset    int64
	stepRatio float64
}

func (v scoreVoice) Schedule(event synth.VoiceEvent) error {
	if trigger, ok := event.Control.(synth.Trigger); ok {
		trigger.OffsetSourceFrame = v.offset
		if v.stepRatio > 0 {
			trigger.Pitch = synth.Pitch{
				Kind:  synth.PitchSampleStep,
				Value: trigger.Pitch.Value * v.stepRatio,
			}
		}
		event.Control = trigger
	}
	return v.Voice.Schedule(event)
}

func leadInstruments(
	ctx context.Context, format audio.Format, samplePath string, root float64,
) ([8]synth.Instrument[float32], error) {
	var lead [8]synth.Instrument[float32]
	clip := make([]float32, clipRate*2/5)
	loopClip := make([]float32, len(clip))
	for i := range clip {
		t := float64(i) / clipRate
		phase := 2 * math.Pi * 220 * t
		taper := min(1, float64(len(clip)-1-i)/(clipRate/80))
		clip[i] = float32(.38 * (math.Sin(phase) + .21*math.Sin(2*phase)) * (1 - 2.4*t) * taper)
		cycle := float64(i) * 2 * math.Pi / 60
		sine := math.Sin(cycle)
		texture := .8 + .2*math.Cos(float64(i-600)*2*math.Pi/900)
		loopClip[i] = float32(.34 * (math.Cos(cycle) + .17*sine*sine*sine) * texture * taper)
	}

	config := synth.PCMInstrumentConfig[float32]{
		Format: audio.Format{
			RateHz: clipRate,
			Layout: audio.MonoLayout,
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
		Samples: audio.Buffer[float32]{clip},
		RootHz:  220,
	}
	var err error
	if samplePath == "" {
		lead[0], err = synth.NewPCMInstrument[float32](config)
	} else {
		var envelope synth.ADSR
		envelope, err = synth.NewADSR(6*time.Millisecond, 0, 1, 40*time.Millisecond)
		if err != nil {
			return lead, err
		}
		lead[0], err = synth.LoadPCMInstrument[float32](ctx, samplePath, synth.PCMFileOptions{
			RootHz:   root,
			Envelope: envelope,
		})
	}
	if err != nil {
		return lead, err
	}
	lead[1] = lead[0]
	config.Envelope, err = synth.NewADSR(250*time.Millisecond, 0, 1, 160*time.Millisecond)
	if err != nil {
		return lead, err
	}
	lead[2], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return lead, err
	}
	config.Samples, config.RootHz = audio.Buffer[float32]{loopClip}, 200
	config.Envelope, err = synth.NewADSR(8*time.Millisecond, 45*time.Millisecond, .82, 40*time.Millisecond)
	if err != nil {
		return lead, err
	}
	forward := &synth.SampleLoop{
		StartFrame: 600,
		EndFrame:   1500,
		Mode:       synth.LoopForward,
	}
	config.Loop = forward
	lead[3], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return lead, err
	}
	lead[3] = preparedInstrument{
		instrument: lead[3],
		events: []synth.VoiceEvent{
			synth.SetPitchAt(
				frameAt(3*bar+3*beat, format),
				synth.Pitch{
					Kind:  synth.PitchHz,
					Value: keyHz(62) * 1.012,
				},
			),
		},
	}
	config.Loop = &synth.SampleLoop{
		StartFrame: 600,
		EndFrame:   1501,
		Mode:       synth.LoopPingPong,
	}
	config.PanEnvelope = synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: -.7,
		}, {
			Tick:  8,
			Value: .7,
		}, {
			Tick:  16,
			Value: -.7,
		}},
		Loop: &synth.EnvelopeLoop{
			StartTick: 0,
			EndTick:   16,
		},
	}
	config.PitchEnvelope = synth.PointEnvelope{
		Points: []synth.EnvelopePoint{{
			Tick:  0,
			Value: 0,
		}, {
			Tick:  4,
			Value: .15,
		}, {
			Tick:  12,
			Value: -.15,
		}, {
			Tick:  16,
			Value: 0,
		}},
		Loop: &synth.EnvelopeLoop{
			StartTick: 0,
			EndTick:   16,
		},
	}
	ping, err := synth.NewPCMInstrument[float32](config)
	if err != nil {
		return lead, err
	}
	for i := 4; i <= 5; i++ {
		begin := time.Duration(i) * bar
		ticks := []time.Duration{begin}
		for at := begin; at < begin+bar; {
			step := 30 * time.Millisecond
			if at >= begin+2*beat {
				step = 18 * time.Millisecond
			}
			at = min(at+step, begin+bar)
			ticks = append(ticks, at)
		}
		lead[i] = preparedInstrument{
			instrument: ping,
			ticks:      ticks,
			offset:     60,
		}
	}
	config.PanEnvelope, config.PitchEnvelope = nil, nil
	config.Loop, config.SustainLoop = nil, forward
	config.Envelope, err = synth.NewADSR(8*time.Millisecond, 55*time.Millisecond, .85, 210*time.Millisecond)
	if err != nil {
		return lead, err
	}
	lead[6], err = synth.NewPCMInstrument[float32](config)
	if err != nil {
		return lead, err
	}
	lead[7] = lead[6]
	return lead, nil
}

func toneBed(format audio.Format) (synth.Instrument[float32], error) {
	mono := format
	mono.RateHz = clipRate
	mono.Layout = audio.MonoLayout
	tone, err := synth.NewTone[float32](mono, 98, .7)
	if err != nil {
		return nil, err
	}
	clip := audio.Buffer[float32]{make([]float32, clipRate/2)}
	if _, err := tone.ReadFrames(clip); err != nil {
		return nil, err
	}
	envelope, err := synth.NewADSR(20*time.Millisecond, 0, 1, 180*time.Millisecond)
	if err != nil {
		return nil, err
	}
	return synth.NewPCMInstrument[float32](synth.PCMInstrumentConfig[float32]{
		Samples:  clip,
		Format:   mono,
		RootHz:   98,
		Envelope: envelope,
		Loop: &synth.SampleLoop{
			StartFrame: 0,
			EndFrame:   int64(len(clip[0])),
		},
	})
}
