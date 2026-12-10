package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

const (
	leadChannel sequencer.ChannelID = iota
	bassChannel
	drumChannel
)

type melodyRow struct{ key, ticks int }

var patterns = [][]melodyRow{
	{{
		60,
		4,
	}, {
		62,
		4,
	}, {
		64,
		4,
	}, {
		60,
		4,
	}},
	{{
		64,
		4,
	}, {
		65,
		4,
	}, {
		67,
		8,
	}},
	{{
		67,
		2,
	}, {
		69,
		2,
	}, {
		67,
		2,
	}, {
		65,
		2,
	}, {
		64,
		4,
	}, {
		60,
		4,
	}},
	{{
		61,
		4,
	}},
	{{
		61,
		4,
	}, {
		60,
		4,
	}, {
		55,
		4,
	}, {
		60,
		8,
	}, {
		0,
		4,
	}},
}

var order = []int{0, 3, 1, 1, 2, 2, 3, 4, 4}

type melodyReplay struct {
	log         io.Writer
	openingPass int
	oldLead     sequencer.VoiceID
}

func (r *melodyReplay) Reset() error {
	r.openingPass = 0
	r.oldLead = 0
	return nil
}

func (r *melodyReplay) StepTick(ctx *sequencer.TickContext) error {
	pos := ctx.Position()
	row := patterns[order[pos.Order]][pos.Row]
	if pos.Tick == 0 {
		if r.log != nil {
			if _, err := fmt.Fprintf(
				r.log,
				"order %d row %d frame %d key %d speed %d\n",
				pos.Order,
				pos.Row,
				ctx.Frame(),
				row.key,
				row.ticks,
			); err != nil {
				return err
			}
		}
		if err := ctx.SetSpeed(row.ticks); err != nil {
			return err
		}
		duration := .1
		if pos.Order == 4 || pos.Order == 5 {
			duration = .08
		}
		if err := ctx.SetTickDuration(duration); err != nil {
			return err
		}
		if err := r.lead(ctx, pos, row); err != nil {
			return err
		}
	}
	if err := r.effect(ctx, pos); err != nil {
		return err
	}
	if err := r.drum(ctx, pos); err != nil {
		return err
	}

	if pos.Tick != row.ticks-1 {
		return nil
	}
	switch {
	case pos.Order == 0 && pos.Row == 3:
		r.openingPass++
		if r.openingPass == 1 {
			return ctx.LoopRow(0)
		}
		return ctx.JumpOrder(2)
	case pos.Order == 5 && pos.Row == 5:
		if err := ctx.JumpOrder(7); err != nil {
			return err
		}
		return ctx.BreakPattern(1)
	case pos.Order == 7 && pos.Row == 3:
		return ctx.BreakPattern(1)
	case pos.Order == 8 && pos.Row == 4:
		ctx.EndSong()
	}
	return nil
}

func (r *melodyReplay) lead(ctx *sequencer.TickContext, pos sequencer.Position, row melodyRow) error {
	if row.key == 0 {
		if old, ok := ctx.ForegroundVoice(leadChannel); ok {
			return ctx.Emit(old, synth.ReleaseAt(ctx.Frame()))
		}
		return nil
	}
	patch := instOneShot
	switch pos.Order {
	case 2:
		patch = instAttack
	case 3:
		patch = instForward
	case 4, 5:
		patch = instPingPong
	case 7, 8:
		patch = instSustain
	}
	const noteGain, instrumentGain, channelGain, songGain = .82, .91, .87, .96
	trigger := synth.Trigger{Pitch: synth.Pitch{
		Kind:  synth.PitchHz,
		Value: keyHz(row.key),
	},
		Gain: noteGain * instrumentGain * channelGain * songGain}
	if patch == instPingPong {
		trigger.OffsetSourceFrame = 60
	}
	if patch == instSustain {
		trigger.Pitch = synth.Pitch{Kind: synth.PitchSampleStep,
			Value: (float64(clipRate) / float64(ctx.RateHz())) * (keyHz(row.key) / 200)}
	}
	prior := sequencer.ReleasePrior
	if pos.Order == 4 && pos.Row == 1 {
		if old, ok := ctx.ForegroundVoice(leadChannel); ok {
			if err := ctx.Emit(old, synth.ReleaseAt(ctx.Frame())); err != nil {
				return err
			}
			r.oldLead = old
			prior = sequencer.KeepPrior
		}
	}
	_, err := ctx.StartVoice(leadChannel, patch, trigger, prior)
	return err
}

type gainEffect float64

func (effect gainEffect) Apply(ctx *sequencer.TickContext) error {
	channel, ok := ctx.Channel()
	if !ok {
		return errors.New("volume effect needs a channel")
	}
	if voice, ok := ctx.ForegroundVoice(channel); ok {
		return ctx.Emit(voice, synth.SetGainAt(ctx.Frame(), float64(effect)))
	}
	return nil
}

func (r *melodyReplay) effect(ctx *sequencer.TickContext, pos sequencer.Position) error {
	frame := ctx.Frame()
	if pos.Order == 2 && pos.Row == 0 && pos.Tick == 2 {
		if old, ok := ctx.ForegroundVoice(leadChannel); ok {
			return ctx.Emit(old, synth.ReleaseAt(frame))
		}
	}
	if pos.Order == 3 && pos.Row == 2 {
		voice, ok := ctx.ForegroundVoice(leadChannel)
		if ok && pos.Tick == 3 {
			if err := ctx.Emit(voice, synth.SetPitchAt(frame, synth.Pitch{
				Kind:  synth.PitchHz,
				Value: keyHz(67) * 1.008,
			})); err != nil {
				return err
			}
		}
		if pos.Tick == 1 {
			scoped, err := ctx.WithChannel(leadChannel)
			if err != nil {
				return err
			}
			var effect sequencer.Effect = gainEffect(.6)
			return effect.Apply(&scoped)
		}
	}
	if pos.Order == 4 && pos.Row == 1 && pos.Tick == 1 && r.oldLead != 0 {
		if err := ctx.Emit(r.oldLead, synth.SetGainAt(frame, .60)); err != nil {
			return err
		}
		r.oldLead = 0
	}

	if pos.Tick == 0 && (pos.Row == 0 || (pos.Row == 1 && pos.Order >= 7)) {
		voice, err := ctx.StartVoice(bassChannel, instSine, synth.Trigger{
			Pitch: synth.Pitch{
				Kind:  synth.PitchHz,
				Value: 130,
			},
			Gain: .034,
		}, sequencer.CutPrior)
		if err != nil {
			return err
		}
		return ctx.Emit(voice, synth.SetPanAt(frame, -.18))
	}
	if pos.Order == 0 && pos.Row == 0 && pos.Tick == 2 {
		if voice, ok := ctx.ForegroundVoice(bassChannel); ok {
			return ctx.Emit(voice, synth.RetriggerAt(frame, 0, false))
		}
	}
	if pos.Order == 0 && pos.Row == 0 && pos.Tick == 3 {
		if voice, ok := ctx.ForegroundVoice(bassChannel); ok {
			return ctx.Emit(voice, synth.SetPitchAt(frame, synth.Pitch{
				Kind:  synth.PitchHz,
				Value: 100,
			}))
		}
	}
	if pos.Order == 0 && pos.Row == 1 && pos.Tick == 0 {
		if voice, ok := ctx.ForegroundVoice(bassChannel); ok {
			return ctx.Emit(voice, synth.CutAt(frame))
		}
	}
	if pos.Tick == 2 && (pos.Row == 2 || pos.Row == 3 && pos.Order >= 7) ||
		pos.Tick == 3 && pos.Row == 5 && (pos.Order == 4 || pos.Order == 5) {
		if voice, ok := ctx.ForegroundVoice(bassChannel); ok {
			return ctx.Emit(voice, synth.FadeAt(frame, int64(ctx.RateHz()/20)))
		}
	}
	return nil
}

func (r *melodyReplay) drum(ctx *sequencer.TickContext, pos sequencer.Position) error {
	hit := pos.Row == 0 || pos.Row == 2
	if pos.Order == 4 || pos.Order == 5 {
		hit = pos.Row == 0 || pos.Row == 4
	}
	if pos.Order >= 7 {
		hit = pos.Row == 1 || pos.Row == 2
	}
	delay := 0
	if pos.Order == 0 && r.openingPass == 1 && pos.Row == 2 {
		delay = 1
	}
	if !hit || pos.Tick != delay {
		return nil
	}
	patch := inst808
	if pos.Order == 0 && r.openingPass == 1 || pos.Order == 3 || pos.Order == 5 || pos.Order == 8 {
		patch = inst909
	}
	_, err := ctx.StartVoice(drumChannel, patch, synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchSampleStep,
			Value: float64(clipRate) / float64(ctx.RateHz()),
		},
		Gain: .34,
	}, sequencer.CutPrior)
	return err
}
