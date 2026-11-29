// Command envelope-and-sample demonstrates pitched samples and voice envelopes.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/synth"
)

func main() {
	out := flag.String("out", "", "write a WAV to this path")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := demoplay.Run(ctx, *out, phrase)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const clipRate = 12000

func phrase(format audio.Format) (audio.Source[float32], int, error) {
	at := func(ms int) int { return ms * format.RateHz / 1000 }
	clip := make([]float32, clipRate*2/5)
	for i := range clip {
		t := float64(i) / clipRate
		edge := min(1, float64(len(clip)-1-i)/(clipRate/80))
		phase := 2 * math.Pi * 220 * t
		clip[i] = float32(.35 * (math.Sin(phase) + .2*math.Sin(2*phase)) * (1 - 2.4*t) * edge)
	}
	config := synth.PCMInstrumentConfig[float32]{
		Samples: audio.Buffer[float32]{clip},
		RootHz:  220,
		Format: audio.Format{
			RateHz: clipRate,
			Layout: audio.MonoLayout,
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		},
	}
	attack, err := synth.NewADSR(300*time.Millisecond, 0, 1, 180*time.Millisecond)
	if err != nil {
		return nil, 0, err
	}
	edge, err := synth.NewADSR(8*time.Millisecond, 0, 1, 20*time.Millisecond)
	if err != nil {
		return nil, 0, err
	}
	tail, err := synth.NewADSR(8*time.Millisecond, 0, 1, 200*time.Millisecond)
	if err != nil {
		return nil, 0, err
	}
	loopClip := make([]float32, len(clip))
	for i := range loopClip {
		phase := float64(i) * 2 * math.Pi / 60
		asymmetry := math.Sin(phase)
		texture := .75 + .25*math.Cos(float64(i-600)*2*math.Pi/900)
		tail := min(1, float64(len(loopClip)-1-i)/(clipRate/80))
		loopClip[i] = float32(.32 * (math.Cos(phase) + .2*asymmetry*asymmetry*asymmetry) * texture * tail)
	}
	forward := &synth.SampleLoop{
		StartFrame: 600,
		EndFrame:   1500,
		Mode:       synth.LoopForward,
	}
	pingPong := &synth.SampleLoop{
		StartFrame: 600,
		EndFrame:   1501,
		Mode:       synth.LoopPingPong,
	}
	movingPan := synth.PointEnvelope{
		Points: []synth.EnvelopePoint{
			{
				Tick:  0,
				Value: -0.7,
			}, {
				Tick:  18,
				Value: 0.7,
			}, {
				Tick:  36,
				Value: -0.7,
			},
		},
		Loop: &synth.EnvelopeLoop{
			StartTick: 0,
			EndTick:   36,
		},
	}
	vibrato := synth.PointEnvelope{
		Points: []synth.EnvelopePoint{
			{
				Tick:  0,
				Value: 0,
			}, {
				Tick:  3,
				Value: .18,
			}, {
				Tick:  9,
				Value: -.18,
			}, {
				Tick:  12,
				Value: 0,
			},
		},
		Loop: &synth.EnvelopeLoop{
			StartTick: 0,
			EndTick:   12,
		},
	}
	// Each bar has eight eighth-note units in the traditional melody.
	type note struct{ key, units int }
	const (
		lowG = 55
		c    = 60
		d    = 62
		e    = 64
		f    = 65
		g    = 67
		a    = 69
	)
	opening := []note{{
		c,
		2,
	}, {
		d,
		2,
	}, {
		e,
		2,
	}, {
		c,
		2,
	}}
	rising := []note{{
		e,
		2,
	}, {
		f,
		2,
	}, {
		g,
		4,
	}}
	running := []note{{
		g,
		1,
	}, {
		a,
		1,
	}, {
		g,
		1,
	}, {
		f,
		1,
	}, {
		e,
		2,
	}, {
		c,
		2,
	}}
	bells := []note{{
		c,
		2,
	}, {
		lowG,
		2,
	}, {
		c,
		4,
	}}
	const unitMS, barMS = 200, 1600

	kicks, err := demoplay.Kicks()
	if err != nil {
		return nil, 0, err
	}
	demo := &sequence{format: format}
	total := 0
	for index, bar := range []struct {
		notes                              []note
		volume, pan                        synth.Envelope
		loop, sustain                      *synth.SampleLoop
		releaseAfterMS, releaseBeforeEndMS int
		bassKey                            int
	}{
		{
			notes:   opening,
			bassKey: 48,
		},
		{
			notes:   opening,
			bassKey: 48,
		},
		{
			notes:          rising,
			volume:         attack,
			releaseAfterMS: 120,
			bassKey:        48,
		},
		{
			notes:   rising,
			volume:  edge,
			loop:    forward,
			bassKey: 48,
		},
		{
			notes:   running,
			volume:  edge,
			pan:     movingPan,
			loop:    pingPong,
			bassKey: 43,
		},
		{
			notes:   running,
			volume:  edge,
			pan:     movingPan,
			loop:    pingPong,
			bassKey: 43,
		},
		{
			notes:              bells,
			volume:             tail,
			sustain:            forward,
			releaseBeforeEndMS: 210,
			bassKey:            48,
		},
		{
			notes:              bells,
			volume:             tail,
			sustain:            forward,
			releaseBeforeEndMS: 210,
			bassKey:            48,
		},
	} {
		config.Envelope, config.PanEnvelope, config.PitchEnvelope = bar.volume, bar.pan, nil
		if bar.pan != nil {
			config.PitchEnvelope = vibrato
		}
		config.Loop, config.SustainLoop = bar.loop, bar.sustain
		config.Samples[0], config.RootHz = clip, 220
		if bar.loop != nil || bar.sustain != nil {
			config.Samples[0], config.RootHz = loopClip, 200
		}
		instrument, err := synth.NewPCMInstrument[float32](config)
		if err != nil {
			return nil, 0, err
		}
		voice, err := instrument.NewVoice(format)
		if err != nil {
			return nil, 0, err
		}
		startMS := 0
		for _, note := range bar.notes {
			endMS := startMS + note.units*unitMS
			pitch := keyPitch(note.key)
			if bar.sustain != nil {
				pitch = synth.Pitch{
					Kind:  synth.PitchSampleStep,
					Value: (float64(clipRate) / float64(format.RateHz)) * (pitch.Value / config.RootHz),
				}
			}
			var offset int64
			if bar.pan != nil {
				offset = 60
			}
			if err := voice.Schedule(synth.TriggerAt(int64(at(startMS)), pitch, .65, offset)); err != nil {
				return nil, 0, err
			}
			if bar.volume != nil {
				releaseMS := endMS - max(38, bar.releaseBeforeEndMS)
				if bar.releaseAfterMS != 0 {
					releaseMS = startMS + bar.releaseAfterMS
				}
				if err := voice.Schedule(synth.ReleaseAt(int64(at(releaseMS)))); err != nil {
					return nil, 0, err
				}
			}
			startMS = endMS
		}
		if bar.pan != nil {
			tickVoice, ok := voice.(synth.TickVoice[float32])
			if !ok {
				return nil, 0, fmt.Errorf("PCM voice does not accept ticks")
			}
			for ms := 0; ms < barMS; {
				duration := 15
				if ms >= 400 {
					duration = 10
				}
				end := min(ms+duration, barMS)
				if err := tickVoice.ScheduleTick(int64(at(ms)), int64(at(end))); err != nil {
					return nil, 0, err
				}
				ms = end
			}
		}
		bass, err := bassLine(format, bar.bassKey, barMS, index == 0)
		if err != nil {
			return nil, 0, err
		}
		rate := float64(format.RateHz)
		drum, err := kicks[(index/2)%len(kicks)].NewVoice(format)
		if err != nil {
			return nil, 0, err
		}
		drumPitch := synth.Pitch{
			Kind:  synth.PitchSampleStep,
			Value: float64(clipRate) / rate,
		}
		for _, beat := range []struct {
			ms   int
			gain float64
		}{{
			ms:   0,
			gain: .36,
		}, {
			ms:   800,
			gain: .27,
		}} {
			if err := drum.Schedule(synth.TriggerAt(int64(at(beat.ms)), drumPitch, beat.gain, 0)); err != nil {
				return nil, 0, err
			}
		}
		if (index/2)%len(kicks) == 1 {
			drumTicks, ok := drum.(synth.TickVoice[float32])
			if !ok {
				return nil, 0, fmt.Errorf("PCM drum voice does not accept ticks")
			}
			for ms := 0; ms < barMS; ms += 40 {
				if err := drumTicks.ScheduleTick(int64(at(ms)), int64(at(ms+40))); err != nil {
					return nil, 0, err
				}
			}
		}
		frames := at(barMS)
		demo.parts = append(demo.parts, part{
			voice:     voice,
			backing:   [2]audio.Source[float32]{bass, drum},
			remaining: frames,
		})
		total += frames
	}

	return demo, total, nil
}

func bassLine(format audio.Format, key, barMS int, continuous bool) (audio.Source[float32], error) {
	root := keyPitch(key)
	if continuous {
		mono := format
		mono.Layout = audio.MonoLayout
		tone, err := synth.NewTone[float32](mono, root.Value, .026)
		if err != nil {
			return nil, err
		}
		matrix := make([][]float64, len(format.Layout))
		for i := range matrix {
			matrix[i] = []float64{1}
		}
		return audio.MapChannels(tone, format.Layout, matrix)
	}
	bass, err := (synth.Sine[float32]{}).NewVoice(format)
	if err != nil {
		return nil, err
	}
	at := func(ms int) int64 { return int64(ms) * int64(format.RateHz) / 1000 }
	rate := float64(format.RateHz)
	cycle := math.Round(float64(at(400)) * root.Value / rate)
	beat := int64(math.Round(cycle * rate / root.Value))
	for _, event := range []synth.VoiceEvent{
		synth.SetPanAt(0, -.2),
		synth.TriggerAt(0, root, .026, 0),
		synth.RetriggerAt(beat, 0, false),
		synth.SetGainAt(beat, .032),
		synth.SetPitchAt(at(800), keyPitch(key-5)),
		synth.FadeAt(at(barMS-120), at(120)),
		synth.CutAt(at(barMS) - 1),
	} {
		if err := bass.Schedule(event); err != nil {
			return nil, err
		}
	}
	return bass, nil
}

func keyPitch(key int) synth.Pitch {
	return synth.Pitch{
		Kind:  synth.PitchHz,
		Value: 440 * math.Exp2(float64(key-69)/12),
	}
}

type part struct {
	voice     synth.Voice[float32]
	backing   [2]audio.Source[float32]
	remaining int
}

type sequence struct {
	format audio.Format
	parts  []part
}

func (s *sequence) PCMFormat() audio.Format { return s.format.Clone() }

func (s *sequence) ReadFrames(dst audio.Buffer[float32]) (int, error) {
	var planes, mixPlanes [2][]float32
	var mix [2][256]float32
	total := 0
	for total < dst.Samples() {
		if len(s.parts) == 0 {
			return total, io.EOF
		}
		current := &s.parts[0]
		block := min(current.remaining, dst.Samples()-total, len(mix[0]))
		for ch := range dst {
			planes[ch] = dst[ch][total : total+block]
			mixPlanes[ch] = mix[ch][:block]
		}
		n, err := current.voice.ReadFrames(planes[:len(dst)])
		if err != nil {
			return total + n, err
		}
		for _, layer := range current.backing {
			mixed, err := layer.ReadFrames(mixPlanes[:len(dst)])
			if err != nil {
				return total, err
			}
			if mixed != n {
				return total, io.ErrUnexpectedEOF
			}
			for ch := range dst {
				for i := range n {
					edge := min(1, float32(current.remaining-i-1)/float32(max(1, s.format.RateHz/100)))
					planes[ch][i] += edge * mixPlanes[ch][i]
				}
			}
		}
		total += n
		current.remaining -= n
		if n == 0 {
			return total, io.ErrNoProgress
		}
		if current.remaining == 0 {
			s.parts = s.parts[1:]
		}
	}
	return total, nil
}
