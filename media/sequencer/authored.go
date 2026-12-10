package sequencer

import (
	"errors"
	"fmt"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

type authoredReplay struct {
	channels     []authoredChannel
	channelCount int
	patterns     []authoredPattern
	order        []PatternID
	slots        []effectSlot
	effects      []Effect
}

type authoredPattern struct {
	cells  []authoredCell
	timing map[int]TickTiming
}

type authoredCell struct {
	action                 NoteAction
	key                    uint8
	instrument             InstrumentID
	gain                   float64
	hasGain                bool
	firstEffect, endEffect int
}

type effectSlot struct {
	pattern             PatternID
	row, channel, index int
	spec                EffectSpec
}

type authoredChannel struct {
	instrument  InstrumentID
	gain, pitch float64
	startFrame  int64
	pending     authoredCell
	delay       int
	hasPending  bool
}

// NewSongPlayer snapshots an authored song and prepares an independent replay.
// An empty order list produces no PCM. Edits apply to subsequently opened players.
func NewSongPlayer[T audio.Sample](song *Song[T], format audio.Format) (*Player[T], error) {
	replay, config, err := compileSong(song, format)
	if err != nil {
		return nil, err
	}
	return NewReplayPlayer(format, replay, config)
}

func compileSong[T audio.Sample](song *Song[T], format audio.Format) (*authoredReplay, ReplayConfig[T], error) {
	var config ReplayConfig[T]
	if song == nil {
		return nil, config, errors.New("sequencer: song is required")
	}
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, config, err
	}
	initial, err := song.timing.tickTiming()
	if err != nil {
		return nil, config, err
	}
	if _, err := quantizeTick(initial.SecondsPerTick, format.RateHz); err != nil {
		return nil, config, fmt.Errorf("initial authored timing: %w", err)
	}
	config = ReplayConfig[T]{
		Channels:      song.channels,
		VoiceLimit:    song.channels,
		InitialTiming: initial,
		OrderRows:     make([]int, len(song.order)),
		Instruments:   make(map[InstrumentID]synth.Instrument[T], len(song.instruments)),
	}
	for i, instrument := range song.instruments {
		config.Instruments[InstrumentID(i+1)] = instrument
	}
	replay := &authoredReplay{
		channelCount: song.channels,
		patterns:     make([]authoredPattern, len(song.patterns)),
		order:        slices.Clone(song.order),
	}
	for i, p := range song.patterns {
		if err := replay.compilePattern(PatternID(i+1), p, len(song.instruments), format.RateHz); err != nil {
			return nil, config, err
		}
	}
	selected := make([]InstrumentID, song.channels)
	for i, id := range replay.order {
		p, err := song.pattern(id)
		if err != nil {
			return nil, config, fmt.Errorf("order %d: %w", i, err)
		}
		config.OrderRows[i] = p.rows
		for j, cell := range replay.patterns[int(id)-1].cells {
			channel := j % song.channels
			if cell.instrument != 0 {
				selected[channel] = cell.instrument
			}
			if cell.action == NoteTrigger && selected[channel] == 0 {
				return nil, config, fmt.Errorf(
					"order %d pattern %d row %d channel %d: note has no instrument",
					i,
					id,
					j/song.channels,
					channel,
				)
			}
		}
	}
	return replay, config, nil
}

func (r *authoredReplay) compilePattern(id PatternID, p pattern, instruments, rate int) error {
	result := authoredPattern{cells: make([]authoredCell, len(p.cells))}
	if len(p.timing) > 0 {
		result.timing = make(map[int]TickTiming, len(p.timing))
	}
	for row := range p.rows {
		if timing, ok := p.timing[row]; ok {
			tick, err := timing.tickTiming()
			if err != nil {
				return fmt.Errorf("pattern %d row %d timing: %w", id, row, err)
			}
			if _, err := quantizeTick(tick.SecondsPerTick, rate); err != nil {
				return fmt.Errorf("pattern %d row %d timing: %w", id, row, err)
			}
			result.timing[row] = tick
		}
		for channel := range r.channelCount {
			index := row*r.channelCount + channel
			cell := p.cells[index]
			if err := validateCell(cell, instruments); err != nil {
				return fmt.Errorf("pattern %d row %d channel %d: %w", id, row, channel, err)
			}
			compiled := authoredCell{
				action:      cell.Action,
				key:         cell.Key,
				instrument:  cell.Instrument,
				firstEffect: len(r.slots),
			}
			if cell.Gain != nil {
				compiled.gain, compiled.hasGain = *cell.Gain, true
			}
			for i, spec := range cell.Effects {
				r.slots = append(r.slots, effectSlot{
					pattern: id,
					row:     row,
					channel: channel,
					index:   i,
					spec:    spec,
				})
			}
			compiled.endEffect = len(r.slots)
			result.cells[index] = compiled
		}
	}
	r.patterns[int(id)-1] = result
	return nil
}

func (r *authoredReplay) Reset() error {
	effects := make([]Effect, len(r.slots))
	for i, slot := range r.slots {
		effect, err := slot.spec.NewEffect()
		if err == nil && effect == nil {
			err = errors.New("sequencer: factory returned a nil effect")
		}
		if err != nil {
			return fmt.Errorf(
				"pattern %d row %d channel %d effect %d: %w",
				slot.pattern,
				slot.row,
				slot.channel,
				slot.index,
				err,
			)
		}
		effects[i] = effect
	}
	channels := make([]authoredChannel, r.channelCount)
	for i := range channels {
		channels[i].gain = 1
		channels[i].startFrame = -1
	}
	r.effects, r.channels = effects, channels
	return nil
}

func (r *authoredReplay) StepTick(ctx *TickContext) error {
	pos := ctx.Position()
	id := r.order[pos.Order]
	p := &r.patterns[int(id)-1]
	if pos.Tick == 0 {
		if timing, ok := p.timing[pos.Row]; ok {
			if err := ctx.SetTickDuration(timing.SecondsPerTick); err != nil {
				return err
			}
			if err := ctx.SetSpeed(timing.TicksPerRow); err != nil {
				return err
			}
		}
	}
	ctx.authored = r.channels
	for channel := range r.channels {
		cell := p.cells[pos.Row*r.channelCount+channel]
		effects := r.effects[cell.firstEffect:cell.endEffect]
		scoped, err := ctx.WithChannel(ChannelID(channel))
		if err != nil {
			return err
		}
		if err := r.channels[channel].step(&scoped, cell, effects); err != nil {
			return fmt.Errorf("pattern %d row %d channel %d: %w", id, pos.Row, channel, err)
		}
	}
	return nil
}

func (c *authoredChannel) step(ctx *TickContext, cell authoredCell, effects []Effect) error {
	if ctx.Tick() == 0 {
		if err := c.beginRow(ctx, cell, effects); err != nil {
			return err
		}
	}
	if c.hasPending && ctx.Tick() == c.delay {
		c.hasPending = false
		if err := c.trigger(ctx, c.pending.key); err != nil {
			return err
		}
	}
	for i, effect := range effects {
		if err := effect.Apply(ctx); err != nil {
			return fmt.Errorf("effect %d: %w", i, err)
		}
	}
	return nil
}

func (c *authoredChannel) beginRow(ctx *TickContext, cell authoredCell, effects []Effect) error {
	c.hasPending = false
	if cell.instrument != 0 {
		c.instrument = cell.instrument
	}
	c.delay = 0
	if cell.action == NoteTrigger {
		for _, effect := range effects {
			if delay, ok := effect.(interface{ authoredDelay() int }); ok {
				c.delay = delay.authoredDelay()
			}
		}
		c.pending, c.hasPending = cell, true
	}
	if cell.hasGain {
		if cell.action == NoteTrigger && c.delay == 0 {
			c.gain = cell.gain
		} else if err := c.setGain(ctx, cell.gain); err != nil {
			return err
		}
	}
	channel, _ := ctx.Channel()
	if voice, ok := ctx.ForegroundVoice(channel); ok {
		switch cell.action {
		case NoteRelease:
			return ctx.Emit(voice, synth.ReleaseAt(ctx.Frame()))
		case NoteCut:
			return ctx.Emit(voice, synth.CutAt(ctx.Frame()))
		}
	}
	return nil
}

func (c *authoredChannel) trigger(ctx *TickContext, key uint8) error {
	if c.instrument == 0 {
		return errors.New("sequencer: note has no selected instrument")
	}
	hz, err := KeyToFrequency(key)
	if err != nil {
		return err
	}
	channel, _ := ctx.Channel()
	if _, err := ctx.StartVoice(channel, c.instrument, synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchHz,
			Value: hz,
		},
		Gain: c.gain,
	}, CutPrior); err != nil {
		return err
	}
	c.pitch, c.startFrame = hz, ctx.Frame()
	return nil
}

func (c *authoredChannel) setGain(ctx *TickContext, gain float64) error {
	channel, _ := ctx.Channel()
	if voice, ok := ctx.ForegroundVoice(channel); ok {
		if err := ctx.Emit(voice, synth.SetGainAt(ctx.Frame(), gain)); err != nil {
			return err
		}
	}
	c.gain = gain
	return nil
}
