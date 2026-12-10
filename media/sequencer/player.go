package sequencer

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/dsp"
	"github.com/BeatGlow/audio/synth"
)

const mixBlockFrames = 256

// Player renders a replay in its negotiated PCM format. Its caller serializes
// reads, seeks, and restarts.
type Player[T audio.Sample] struct {
	format      audio.Format
	replay      Replay
	config      ReplayConfig[T]
	initialTick fixedTick

	tick           tickState
	clock          tickClock
	position       Position
	frame, tickEnd int64
	repeats        int
	finished       bool
	failure        error
	visitedRows    map[orderLoopVisit]struct{}

	slots       []voiceSlot[T]
	foreground  map[ChannelID]VoiceID
	lastVoiceID VoiceID
	clickTail   [2]float64

	mix                        dsp.MixBuffer[T]
	input, readView, writeView audio.Buffer[T]
}

type orderLoopVisit struct {
	position Position
	key      uint64
}

// NewReplayPlayer validates and snapshots the replay configuration and resets
// the replay. An empty order list plays no frames. The replay instance is
// mutable and belongs exclusively to the returned player.
func NewReplayPlayer[T audio.Sample](
	format audio.Format, replay Replay, config ReplayConfig[T],
) (*Player[T], error) {
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	if replay == nil {
		return nil, errors.New("sequencer: replay is required")
	}
	if config.Channels <= 0 || uint64(config.Channels) > uint64(math.MaxUint32)+1 ||
		config.VoiceLimit <= 0 || uint64(config.VoiceLimit) > math.MaxUint32 || config.RepeatCount < 0 {
		return nil, errors.New("sequencer: invalid channel, voice, or repeat count")
	}
	if !(config.MixGain >= 0 && config.MixGain <= 1) {
		return nil, errors.New("sequencer: mix gain must be between zero and one")
	}
	for _, rows := range config.OrderRows {
		if rows <= 0 {
			return nil, errors.New("sequencer: orders must have a positive row count")
		}
	}
	for id, instrument := range config.Instruments {
		if instrument == nil {
			return nil, fmt.Errorf("sequencer: instrument %d is nil", id)
		}
	}
	if config.InitialTiming.TicksPerRow <= 0 {
		return nil, errors.New("sequencer: speed must be positive")
	}
	initial, err := quantizeTick(config.InitialTiming.SecondsPerTick, format.RateHz)
	if err != nil {
		return nil, err
	}
	channels := len(format.Layout)
	if channels > math.MaxInt/mixBlockFrames {
		return nil, errors.New("sequencer: mix block is too large")
	}
	config.OrderRows = slices.Clone(config.OrderRows)
	config.Instruments = maps.Clone(config.Instruments)
	p := &Player[T]{
		format:      format.Clone(),
		replay:      replay,
		config:      config,
		initialTick: initial,
		foreground:  make(map[ChannelID]VoiceID),
		mix:         dsp.NewMixBuffer[T](len(format.Layout), mixBlockFrames, format.Encoding.Bits),
		input:       make(audio.Buffer[T], channels),
		readView:    make(audio.Buffer[T], channels),
		writeView:   make(audio.Buffer[T], channels),
	}
	p.tick.host, p.tick.channels = p, config.Channels
	store := make([]T, channels*mixBlockFrames)
	for ch := range p.input {
		offset := ch * mixBlockFrames
		p.input[ch] = store[offset : offset+mixBlockFrames : offset+mixBlockFrames]
	}
	if err := p.Restart(); err != nil {
		return nil, err
	}
	return p, nil
}

// PCMFormat returns the format used for the player's entire lifetime.
func (p *Player[T]) PCMFormat() audio.Format { return p.format.Clone() }

// PreferredBlockFrames reports the number of frames in the internal mix block.
func (p *Player[T]) PreferredBlockFrames() int { return mixBlockFrames }

// SeekTime positions the player at or immediately before at. Forward seeks
// advance the current replay and voices. Backward seeks replay from the start.
// Seeking beyond the end returns the actual end time and io.EOF.
func (p *Player[T]) SeekTime(at time.Duration) (time.Duration, error) {
	target, ok := audio.FrameAt(at, p.format.RateHz)
	if !ok {
		return 0, errors.New("sequencer: invalid seek time")
	}
	return p.seekFrame(target)
}

// SeekFrame positions the player on its zero-based output timeline.
// A request beyond the rendered pass reaches its end and returns io.EOF.
func (p *Player[T]) SeekFrame(frame int64) error {
	_, err := p.seekFrame(frame)
	return err
}

func (p *Player[T]) seekFrame(target int64) (time.Duration, error) {
	if target < 0 {
		return 0, errors.New("sequencer: invalid seek frame")
	}
	if p.tick.active {
		return 0, errors.New("sequencer: cannot seek the player during StepTick")
	}
	if target < p.frame || p.failure != nil {
		if err := p.Restart(); err != nil {
			return p.frameTime(), err
		}
	}
	if target == p.frame {
		return p.frameTime(), nil
	}
	_, err := p.readFrames(nil, target-p.frame)
	if errors.Is(err, io.EOF) && p.frame == target {
		err = nil
	}
	return p.frameTime(), err
}

func (p *Player[T]) frameTime() time.Duration {
	// A seek only advances as far as a valid time.Duration target.
	at, _ := audio.TimeAtFrame(p.frame, p.format.RateHz)
	return at
}

// Position returns the tick containing the next frame to render. At EOF it
// retains the final rendered tick.
func (p *Player[T]) Position() Position { return p.position }

// Restart starts a new pass at frame zero with the configured repeat count.
func (p *Player[T]) Restart() error {
	if p.tick.active {
		return errors.New("sequencer: cannot restart the player during StepTick")
	}
	if err := p.replay.Reset(); err != nil {
		p.failure = fmt.Errorf("sequencer: reset replay: %w", err)
		return p.failure
	}
	p.clearVoices()
	p.frame, p.tickEnd, p.clock = 0, 0, tickClock{}
	p.failure = nil
	p.finished = len(p.config.OrderRows) == 0
	p.repeats = p.config.RepeatCount
	p.resetPassTiming()
	return nil
}

func (p *Player[T]) resetPassTiming() {
	p.position = Position{}
	if p.config.StopAtOrderLoop {
		if p.visitedRows == nil {
			p.visitedRows = make(map[orderLoopVisit]struct{})
		}
		clear(p.visitedRows)
		p.visitedRows[orderLoopVisit{position: p.position}] = struct{}{}
	}
	p.tick.length = p.initialTick
	p.tick.speed = p.config.InitialTiming.TicksPerRow
	p.tick.flow = noFlow()
	p.tick.orderLoopKey = 0
	p.tick.rowRepeat, p.tick.rowRepeats = 0, 0
}

// ReadFrames renders whole or partial ticks. The final call can return PCM
// together with io.EOF. Restart is required to render again after a replay
// or voice error. SeekTime can also reset and replay after an error.
func (p *Player[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if p.tick.active {
		return 0, errors.New("sequencer: cannot read the player during StepTick")
	}
	if p.failure == nil && !p.finished && len(dst) != len(p.format.Layout) {
		return 0, fmt.Errorf("%w: sequencer buffer has wrong channel count", audio.ErrFormat)
	}
	n, err := p.readFrames(dst, int64(dst.Frames()))
	return int(n), err
}

func (p *Player[T]) readFrames(dst audio.Buffer[T], total int64) (int64, error) {
	if p.failure != nil {
		return 0, p.failure
	}
	if p.finished {
		return 0, io.EOF
	}
	var written int64
	for written < total {
		if p.frame == p.tickEnd {
			if err := p.beginTick(); err != nil {
				p.failure = err
				return written, err
			}
		}
		block := int(min(total-written, mixBlockFrames, p.tickEnd-p.frame))
		if err := p.renderBlock(dst, int(written), block); err != nil {
			p.failure = err
			return written, err
		}
		p.frame += int64(block)
		written += int64(block)
		if p.frame == p.tickEnd {
			if err := p.finishTick(); err != nil {
				p.failure = err
				return written, err
			}
			if p.finished {
				return written, io.EOF
			}
		}
	}
	return written, nil
}

func (p *Player[T]) beginTick() error {
	p.tick.generation++
	ctx := TickContext{
		state:      &p.tick,
		generation: p.tick.generation,
		position:   p.position,
		frame:      p.frame,
		rate:       p.format.RateHz,
	}
	p.tick.active = true
	err := p.replay.StepTick(&ctx)
	p.tick.active = false
	if err != nil {
		return fmt.Errorf("sequencer: replay at %+v: %w", p.position, err)
	}
	end, err := p.clock.advance(p.tick.length, p.config.InitialTiming.TruncateFrames)
	if err != nil {
		return err
	}
	p.tickEnd = end
	for _, slot := range p.slots {
		if tick, ok := slot.voice.(synth.TickVoice[T]); ok {
			if err := tick.ScheduleTick(p.frame-slot.origin, end-slot.origin); err != nil {
				return fmt.Errorf("sequencer: queue voice %d tick: %w", slot.id, err)
			}
		}
	}
	return nil
}

func (p *Player[T]) finishTick() error {
	if p.position.Tick+1-p.tick.speed < p.tick.flow.extraTicks {
		p.position.Tick++
		return nil
	}
	if p.tick.rowRepeat < p.tick.rowRepeats {
		p.tick.rowRepeat++
		p.position.Tick = 0
		return nil
	}
	p.tick.rowRepeat, p.tick.rowRepeats = 0, 0
	next, end, err := p.tick.flow.next(p.position, p.config.OrderRows)
	if err != nil {
		return fmt.Errorf("sequencer: flow at %+v: %w", p.position, err)
	}
	if !end && p.visitedRows != nil {
		visit := orderLoopVisit{position: next, key: p.tick.orderLoopKey}
		_, visited := p.visitedRows[visit]
		end = visited && p.tick.flow.jump >= 0
		p.visitedRows[visit] = struct{}{}
	}
	if !end {
		p.position, p.tick.flow = next, noFlow()
		return nil
	}
	if err := p.cutAll(); err != nil {
		return err
	}
	if p.repeats == 0 {
		p.finished = true
		return nil
	}
	if err := p.replay.Reset(); err != nil {
		return fmt.Errorf("sequencer: reset replay for repeat: %w", err)
	}
	p.repeats--
	p.resetPassTiming()
	return nil
}
