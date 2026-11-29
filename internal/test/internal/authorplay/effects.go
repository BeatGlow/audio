package authorplay

import (
	"errors"
	"time"

	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
)

type visitGainSpec struct{ first, again float64 }

func (s visitGainSpec) NewEffect() (tracker.Effect, error) {
	return &visitGain{
		first: s.first,
		again: s.again,
	}, nil
}

type visitGain struct {
	first, again float64
	visits       int
}

func (e *visitGain) Apply(ctx *tracker.TickContext) error {
	if ctx.Tick() != 0 {
		return nil
	}
	e.visits++
	gain := e.again
	if e.visits == 1 {
		gain = e.first
	}
	if voice, ok := foreground(ctx); ok {
		return ctx.Emit(voice, synth.SetGainAt(ctx.Frame(), gain))
	}
	return errors.New("visit gain needs a triggered note")
}

type gateEffect int

func (g gateEffect) NewEffect() (tracker.Effect, error) { return g, nil }
func (g gateEffect) Apply(ctx *tracker.TickContext) error {
	if ctx.Tick() == int(g) {
		if voice, ok := foreground(ctx); ok {
			return ctx.Emit(voice, synth.ReleaseAt(ctx.Frame()))
		}
	}
	return nil
}

type panEffect float64

func (p panEffect) NewEffect() (tracker.Effect, error) { return p, nil }
func (p panEffect) Apply(ctx *tracker.TickContext) error {
	if ctx.Tick() == 0 {
		if voice, ok := foreground(ctx); ok {
			return ctx.Emit(voice, synth.SetPanAt(ctx.Frame(), float64(p)))
		}
	}
	return nil
}

type fadeEffect time.Duration

func (f fadeEffect) NewEffect() (tracker.Effect, error) { return f, nil }
func (f fadeEffect) Apply(ctx *tracker.TickContext) error {
	if ctx.Tick() == 3 {
		if voice, ok := foreground(ctx); ok {
			frames := int64(float64(time.Duration(f)) / float64(time.Second) * float64(ctx.RateHz()))
			return ctx.Emit(voice, synth.FadeAt(ctx.Frame(), max(1, frames)))
		}
	}
	return nil
}

type rawNote struct {
	id           tracker.InstrumentID
	gain, ratio  float64
	sourceRate   int
	offset       int64
	prior        tracker.PriorVoice
	releasePrior bool
}

func (n rawNote) NewEffect() (tracker.Effect, error) { return n, nil }
func (n rawNote) Apply(ctx *tracker.TickContext) error {
	if ctx.Tick() != 0 {
		return nil
	}
	channel, ok := ctx.Channel()
	if !ok {
		return errors.New("PCM trigger needs a channel")
	}
	if n.releasePrior {
		if voice, ok := foreground(ctx); ok {
			if err := ctx.Emit(voice, synth.ReleaseAt(ctx.Frame())); err != nil {
				return err
			}
		}
	}
	_, err := ctx.StartVoice(channel, n.id, synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchSampleStep,
			Value: n.ratio * float64(n.sourceRate) / float64(ctx.RateHz()),
		},
		Gain:              n.gain,
		OffsetSourceFrame: n.offset,
	}, n.prior)
	return err
}

type jumpBreak struct{ order, row int }

func (j jumpBreak) NewEffect() (tracker.Effect, error) { return j, nil }
func (j jumpBreak) Apply(ctx *tracker.TickContext) error {
	if ctx.Tick() != 0 {
		return nil
	}
	if err := ctx.JumpOrder(j.order); err != nil {
		return err
	}
	return ctx.BreakPattern(j.row)
}

type tailLoopSpec struct{ row int }
type tailLoop struct{ row, visits int }

func (s tailLoopSpec) NewEffect() (tracker.Effect, error) { return &tailLoop{row: s.row}, nil }
func (e *tailLoop) Apply(ctx *tracker.TickContext) error {
	if ctx.Tick() != 0 {
		return nil
	}
	e.visits++
	if e.visits%2 == 1 {
		return ctx.LoopRow(e.row)
	}
	if ctx.Position().Order == 2 {
		ctx.EndSong()
	}
	return nil
}

func foreground(ctx *tracker.TickContext) (tracker.VoiceID, bool) {
	channel, ok := ctx.Channel()
	if !ok {
		return 0, false
	}
	return ctx.ForegroundVoice(channel)
}
