package sequencer

import (
	"errors"
	"math"

	"github.com/BeatGlow/audio/synth"
)

func validGain(gain float64) bool { return gain >= 0 && gain <= 1 }

// Volume sets the channel's linear gain on tick zero. It applies to the
// foreground voice and stays in effect for later notes on the channel.
type Volume struct{ Gain float64 }

func (v Volume) NewEffect() (Effect, error) {
	if !validGain(v.Gain) {
		return nil, errors.New("sequencer: volume gain must be in [0, 1]")
	}
	return volumeEffect(v), nil
}

type volumeEffect Volume

func (v volumeEffect) Apply(ctx *TickContext) error {
	if ctx.Tick() != 0 {
		return nil
	}
	state, err := ctx.authoredChannel()
	if err != nil {
		return err
	}
	return state.setGain(ctx, v.Gain)
}

// PitchSlide changes the foreground pitch by the given semitones per
// nonzero tick. A new trigger uses its own key as the starting pitch.
type PitchSlide struct{ SemitonesPerTick float64 }

func (s PitchSlide) NewEffect() (Effect, error) {
	ratio := math.Exp2(s.SemitonesPerTick / 12)
	if !(ratio > 0) || math.IsInf(ratio, 0) {
		return nil, errors.New("sequencer: pitch slide requires a finite, representable interval")
	}
	return pitchSlideEffect(ratio), nil
}

type pitchSlideEffect float64

func (s pitchSlideEffect) Apply(ctx *TickContext) error {
	if ctx.Tick() == 0 {
		return nil
	}
	state, err := ctx.authoredChannel()
	if err != nil {
		return err
	}
	channel, _ := ctx.Channel()
	voice, ok := ctx.ForegroundVoice(channel)
	if !ok || state.pitch == 0 || state.startFrame == ctx.Frame() {
		return nil
	}
	pitch := state.pitch * float64(s)
	if err := ctx.Emit(voice, synth.SetPitchAt(ctx.Frame(), synth.Pitch{
		Kind:  synth.PitchHz,
		Value: pitch,
	})); err != nil {
		return err
	}
	state.pitch = pitch
	return nil
}

// NoteDelay shifts this cell's trigger to a later tick of the current row.
// The last delay in the cell wins. A delay beyond the row suppresses its note.
type NoteDelay struct{ Ticks int }

func (d NoteDelay) NewEffect() (Effect, error) {
	if d.Ticks < 0 {
		return nil, errors.New("sequencer: note delay must be nonnegative")
	}
	return delayEffect(d), nil
}

type delayEffect NoteDelay

func (d delayEffect) Apply(*TickContext) error { return nil }
func (d delayEffect) authoredDelay() int       { return d.Ticks }

// Retrigger restarts the foreground sound on each positive multiple of Every
// ticks within the row. It skips the tick of a new note trigger.
type Retrigger struct {
	Every         int
	ResetEnvelope bool
}

func (r Retrigger) NewEffect() (Effect, error) {
	if r.Every <= 0 {
		return nil, errors.New("sequencer: retrigger interval must be positive")
	}
	return retriggerEffect(r), nil
}

type retriggerEffect Retrigger

func (r retriggerEffect) Apply(ctx *TickContext) error {
	if ctx.Tick() == 0 || ctx.Tick()%r.Every != 0 {
		return nil
	}
	state, err := ctx.authoredChannel()
	if err != nil {
		return err
	}
	channel, _ := ctx.Channel()
	voice, ok := ctx.ForegroundVoice(channel)
	if !ok || state.startFrame == ctx.Frame() {
		return nil
	}
	return ctx.Emit(voice, synth.RetriggerAt(ctx.Frame(), 0, r.ResetEnvelope))
}

func (ctx *TickContext) authoredChannel() (*authoredChannel, error) {
	if !ctx.valid() || !ctx.scoped || uint64(ctx.channel) >= uint64(len(ctx.authored)) {
		return nil, errors.New("sequencer: authored effect requires a channel-scoped song tick")
	}
	return &ctx.authored[ctx.channel], nil
}
