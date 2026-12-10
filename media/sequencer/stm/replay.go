// The STM replay arithmetic is adapted from st2play (Copyright 2017
// Sergei "x0r" Kolzun). See LICENSE.st2play.

package stm

import (
	"errors"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
)

// ProfileName identifies the native four-channel STM replay and mono mixer.
const ProfileName = "STM mono"

// Driver selects a Scream Tracker 2 playback revision. Later trackers share
// the 2.21 on-disk marker, so the caller chooses their playback behavior.
type Driver uint8

const (
	ST22  Driver = iota // Original 2.2 replay from st2play's master branch.
	ST224               // 2.24 arpeggio and sample tuning.
	ST23                // 2.3 clock, mixer, and combined effects.
)

// Replay applies native STM row and tick rules over a single mono PCM mixer.
type Replay[T audio.Sample] struct {
	module    *Module
	tempo     uint8
	nextOrder int
	visited   [128]bool
	voices    [channels]channel
	started   bool
	driver    Driver
}

type replayOptions struct {
	Driver Driver
}

// Option adjusts how [NewReplay] builds an STM replay.
type Option func(*replayOptions)

// WithDriver selects the Scream Tracker 2 driver. The default is [ST22].
func WithDriver(driver Driver) Option {
	return func(o *replayOptions) { o.Driver = driver }
}

// NewReplay builds the STM replay and its shared sequencer player configuration
// for the selected Scream Tracker 2 driver.
func NewReplay[T audio.Sample](m *Module, opts ...Option) (*Replay[T], sequencer.ReplayConfig[T], error) {
	var options replayOptions
	for _, opt := range opts {
		opt(&options)
	}
	driver := options.Driver
	var config sequencer.ReplayConfig[T]
	if m == nil || len(m.Orders) == 0 || len(m.Orders) > 128 {
		return nil, config, errors.New("STM replay requires a parsed module with playable orders")
	}
	if driver > ST23 {
		return nil, config, errors.New("unknown STM playback driver")
	}
	config.OrderRows = make([]int, len(m.Orders))
	for i, pattern := range m.Orders {
		if int(pattern) >= len(m.Patterns) {
			return nil, config, errors.New("STM replay order refers to a missing pattern")
		}
		config.OrderRows[i] = rows
	}
	replay := &Replay[T]{
		module: m,
		driver: driver,
	}
	config.Channels, config.VoiceLimit = 1, 1
	config.InitialTiming = sequencer.TickTiming{
		SecondsPerTick: 1.0 / 49,
		TicksPerRow:    max(1, int(m.Tempo>>4)),
	}
	config.Instruments = map[sequencer.InstrumentID]synth.Instrument[T]{1: busInstrument[T]{
		voices: &replay.voices,
		driver: driver,
	}}
	return replay, config, nil
}

// Reset clears all effect and mixer state for another pass.
func (r *Replay[T]) Reset() error {
	r.tempo, r.nextOrder, r.started = r.module.Tempo, -1, false
	clear(r.visited[:])
	clear(r.voices[:])
	for i := range r.voices {
		r.voices[i].start = noLoop
	}
	return nil
}

var tempoFactors = [...]int{140, 50, 25, 15, 10, 7, 6, 4, 3, 3, 2, 2, 2, 2, 1, 1}

// StepTick applies STM commands and updates the mono mixer registers.
func (r *Replay[T]) StepTick(ctx *sequencer.TickContext) error {
	if !r.started {
		if _, err := ctx.StartVoice(0, 1, synth.Trigger{Gain: 1}, sequencer.CutPrior); err != nil {
			return err
		}
		r.started = true
	}
	// ST2 reloads its sample counter before the row can change tempo.
	frequency := 49 - (tempoFactors[r.tempo>>4] * int(r.tempo&15) >> 4)
	if r.driver == ST23 {
		frequency++
	}
	if frequency <= 0 {
		return errors.New("STM tempo produces a nonpositive tick frequency")
	}
	rate := ctx.RateHz()
	if err := ctx.SetTickDuration(float64(rate/frequency) / float64(rate)); err != nil {
		return err
	}
	pos := ctx.Position()
	row := r.module.Patterns[r.module.Orders[pos.Order]][pos.Row]
	changeOrder := pos.Row == rows-1
	if pos.Tick == 0 && pos.Row == 0 {
		r.visited[pos.Order] = true
	}
	for i, cell := range row {
		state := &r.voices[i]
		if pos.Tick == 0 {
			state.parameter = cell.Param
			r.applyNote(state, cell, rate)
			switch cell.Command {
			case 1:
				if cell.Param != 0 {
					r.tempo = cell.Param
				}
			case 2:
				r.nextOrder = int(cell.Param)
			case 3:
				changeOrder = true
			}
		}
		if pos.Tick != 0 || cell.Command == 9 {
			remaining := max(1, int(r.tempo>>4)) - 1 - pos.Tick
			state.applyEffect(cell.Command, rate, remaining, r.driver)
		}
		state.mixVolume = state.volume * uint16(r.module.GlobalVolume) >> 6
	}
	if pos.Tick != 0 {
		return nil
	}
	if err := ctx.SetSpeed(max(1, int(r.tempo>>4))); err != nil {
		return err
	}
	if changeOrder && r.nextOrder >= 0 {
		next := r.nextOrder
		r.nextOrder = -1
		if next >= len(r.module.Orders) || r.visited[next] {
			ctx.EndSong()
			return nil
		}
		return ctx.JumpOrder(next)
	}
	if changeOrder && pos.Row < rows-1 {
		return ctx.BreakPattern(0)
	}
	return nil
}

const noLoop = math.MaxUint16

type channel struct {
	pcm                           []int8
	start, end                    uint16
	period, target                uint16
	position, step                uint32
	volume, baseVolume, mixVolume uint16
	tremor                        uint8
	tremorOn                      bool
	vibrato                       uint8
	lastNote, parameter           uint8
	portaParam, vibratoParam      uint8
	sampleRate                    int
}

var periods = [...]uint16{17080, 16012, 15184, 14236, 13664, 12808, 12008, 11388, 10676, 10248, 9608, 9108}

var periods23 = [...]uint16{17120, 16160, 15240, 14400, 13560, 12800, 12080, 11400, 10760, 10160, 9600, 9070}

func notePeriod(note uint8, driver Driver) uint16 {
	// The later replayers' arpeggio can wrap B through table index 255.
	if note == 255 {
		if driver == ST224 {
			return 0x3e83
		}
		if driver == ST23 {
			return 0xe6d1
		}
	}
	if note&15 >= uint8(len(periods)) {
		return 0
	}
	if driver == ST23 {
		return periods23[note&15] >> (note >> 4)
	}
	return periods[note&15] >> (note >> 4)
}

func (c *channel) tunedPeriod(note uint8, driver Driver) uint16 {
	referenceRate, defaultRate := 8448, 8888
	if driver == ST23 {
		referenceRate, defaultRate = 8192, 8192
	}
	rate := c.sampleRate
	if rate == 0 {
		rate = defaultRate
	}
	return uint16(int(notePeriod(note, driver)) * referenceRate / rate)
}

func (r *Replay[T]) applyNote(c *channel, cell Cell, rate int) {
	if cell.Volume != 65 {
		c.volume, c.baseVolume = uint16(cell.Volume), uint16(cell.Volume)
	}
	if cell.Command == 7 {
		if cell.Note != 255 {
			c.target = notePeriod(cell.Note, r.driver)
			if r.driver == ST23 {
				c.target = c.tunedPeriod(cell.Note, r.driver)
			}
		}
		return
	}
	sampleRate := 8448
	note := cell.Note
	if cell.Instrument != 0 {
		sample := &r.module.Samples[cell.Instrument-1]
		if cell.Volume == 65 {
			c.volume, c.baseVolume = uint16(sample.Volume), uint16(sample.Volume)
		}
		c.pcm = sample.PCM
		c.sampleRate = sample.Rate
		c.start, c.end = uint16(sample.LoopStart), uint16(sample.LoopEnd)
		if c.end == noLoop {
			c.end = uint16(sample.Length)
		}
		if sample.Rate != 0 {
			sampleRate = sample.Rate
		}
		if r.driver != ST22 && len(c.pcm) == 0 {
			note = 254
		}
	}
	if note == 255 {
		return
	}
	c.position = 0
	if note == 254 {
		c.start, c.end = noLoop, 0
		return
	}
	c.lastNote = note
	c.period = uint16(int(notePeriod(note, r.driver)) * 8448 / sampleRate)
	if r.driver != ST22 {
		c.period = c.tunedPeriod(note, r.driver)
	}
	c.target = c.period
	c.updateStep(rate, r.driver)
}

func (c *channel) updateStep(rate int, driver Driver) {
	c.step = 0
	if c.period >= 551 {
		base := uint32(36072500)
		if driver == ST23 {
			base = 35468950
		}
		hz := base / uint32(c.period)
		c.step = (hz / uint32(rate)) << 16
		c.step |= (hz % uint32(rate)) << 16 / uint32(rate)
	}
}
