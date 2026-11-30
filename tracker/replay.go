// Package tracker renders tick-based replays using synth voices.
package tracker

import (
	"errors"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

// Replay supplies the notes and effects for each logical tick. The player
// owns the replay instance and calls Reset before each pass and restart.
type Replay interface {
	// Reset restores the playback state at the start of the module or song.
	Reset() error
	// StepTick schedules the next logical tick. The context is valid until the call returns.
	StepTick(ctx *TickContext) error
}

// Effect applies a replay operation to a tick, optionally scoped to a channel.
type Effect interface {
	// Apply schedules an effect during the current logical tick.
	Apply(ctx *TickContext) error
}

// ChannelID is a zero-based channel index. A VoiceID identifies one playback
// instance. InstrumentID indexes a replay's instrument bank.
type (
	ChannelID    uint32
	VoiceID      uint32
	InstrumentID uint32
)

// Position gives the zero-based order, row, and tick.
type Position struct {
	Order int
	Row   int
	Tick  int
}

// TickTiming specifies the duration of a tick and the tick limit of a row.
type TickTiming struct {
	SecondsPerTick float64
	TicksPerRow    int
	TruncateFrames bool // Floor accumulated tick boundaries instead of rounding to nearest.
}

// ReplayConfig describes the shared topology and timing of a replay. Native
// pattern and cell data belong to the replay.
type ReplayConfig[T audio.Sample] struct {
	Channels      int
	OrderRows     []int // Row count for each playable order.
	Instruments   map[InstrumentID]synth.Instrument[T]
	InitialTiming TickTiming
	VoiceLimit    int
	RepeatCount   int     // Additional passes after the first.
	MixGain       float64 // Gain before clipping, or zero for unity gain.

	// StopAtOrderLoop ends a pass when an order jump returns to an already
	// visited row with the same loop key. Pattern loops requested through
	// LoopRow still play out.
	StopAtOrderLoop bool

	// WrapWAVMixAccumulator reproduces the Impulse Tracker WAV mixer's
	// signed 32-bit overflow before applying MixGain and clipping.
	WrapWAVMixAccumulator bool
}

// PriorVoice selects what happens to the previous foreground voice.
type PriorVoice uint8

const (
	CutPrior     PriorVoice = iota // Stop the previous voice immediately.
	ReleasePrior                   // Let the previous voice complete its release.
	KeepPrior                      // Leave the previous voice playing.
)

type tickHost interface {
	foregroundVoice(ChannelID) (VoiceID, bool)
	voicePresent(VoiceID) bool
	voiceRunningBackward(VoiceID) bool
	startVoice(ChannelID, InstrumentID, synth.Trigger, PriorVoice) (VoiceID, error)
	emit(VoiceID, synth.VoiceEvent) error
}

type tickState struct {
	host         tickHost
	generation   uint64
	active       bool
	channels     int
	length       fixedTick
	speed        int
	flow         rowFlow
	rowRepeat    int
	rowRepeats   int
	orderLoopKey uint64
}

var errTickContext = errors.New("tracker: tick context is outside StepTick")

// TickContext exposes one tick's position and accepts playback requests.
// The context and channel-scoped copies are valid only during StepTick.
type TickContext struct {
	state      *tickState
	generation uint64
	position   Position
	frame      int64
	rate       int
	channel    ChannelID
	scoped     bool
	authored   []authoredChannel
}

func (ctx *TickContext) valid() bool {
	return ctx != nil && ctx.state != nil && ctx.state.active && ctx.state.generation == ctx.generation
}

// Position returns the order, row, and tick being processed.
func (ctx *TickContext) Position() Position { return ctx.position }

// Frame returns the current tick boundary in song frames.
func (ctx *TickContext) Frame() int64 { return ctx.frame }

// RateHz returns the output sample rate.
func (ctx *TickContext) RateHz() int { return ctx.rate }

// Tick returns the current row-relative tick.
func (ctx *TickContext) Tick() int { return ctx.position.Tick }

// RowRepeat returns the number of elapsed extra cycles of the current row.
// The first cycle returns zero.
func (ctx *TickContext) RowRepeat() int {
	if !ctx.valid() {
		return 0
	}
	return ctx.state.rowRepeat
}

// Channel returns the context's channel scope, if any.
func (ctx *TickContext) Channel() (ChannelID, bool) { return ctx.channel, ctx.scoped }

// WithChannel returns a copy that shares the current tick's requests.
func (ctx *TickContext) WithChannel(channel ChannelID) (TickContext, error) {
	if !ctx.valid() {
		return TickContext{}, errTickContext
	}
	if uint64(channel) >= uint64(ctx.state.channels) {
		return TickContext{}, errors.New("tracker: channel is out of range")
	}
	scoped := *ctx
	scoped.channel, scoped.scoped = channel, true
	return scoped, nil
}

// ForegroundVoice returns the currently assigned voice for a channel.
func (ctx *TickContext) ForegroundVoice(channel ChannelID) (VoiceID, bool) {
	if !ctx.valid() {
		return 0, false
	}
	return ctx.state.host.foregroundVoice(channel)
}

// VoicePresent reports whether a foreground or detached voice is still playing.
func (ctx *TickContext) VoicePresent(voice VoiceID) bool {
	return ctx.valid() && ctx.state.host.voicePresent(voice)
}

// VoiceRunningBackward reports the cursor direction of a PCM voice.
func (ctx *TickContext) VoiceRunningBackward(voice VoiceID) bool {
	return ctx.valid() && ctx.state.host.voiceRunningBackward(voice)
}

// StartVoice installs a new foreground voice at this tick's first frame.
func (ctx *TickContext) StartVoice(
	channel ChannelID, instrument InstrumentID, trigger synth.Trigger, prior PriorVoice,
) (VoiceID, error) {
	if !ctx.valid() {
		return 0, errTickContext
	}
	return ctx.state.host.startVoice(channel, instrument, trigger, prior)
}

// Emit schedules a control whose song-frame timestamp equals Frame.
func (ctx *TickContext) Emit(voice VoiceID, event synth.VoiceEvent) error {
	if !ctx.valid() {
		return errTickContext
	}
	if event.Frame != ctx.frame {
		return errors.New("tracker: voice event must be on the current tick boundary")
	}
	return ctx.state.host.emit(voice, event)
}

// SetTickDuration changes this tick and future ticks until the next change.
func (ctx *TickContext) SetTickDuration(seconds float64) error {
	if !ctx.valid() {
		return errTickContext
	}
	duration, err := quantizeTick(seconds, ctx.rate)
	if err != nil {
		return err
	}
	ctx.state.length = duration
	return nil
}

// SetTickFrames sets this tick's duration to an exact number of output
// frames. The duration carries forward until another timing change.
func (ctx *TickContext) SetTickFrames(frames int64) error {
	if !ctx.valid() {
		return errTickContext
	}
	if frames <= 0 || frames >= 1<<32 {
		return errors.New("tracker: tick must contain between 1 and 4294967295 frames")
	}
	ctx.state.length = fixedTick(uint64(frames) << 32)
	return nil
}

// SetSpeed changes the tick limit of this row and subsequent rows.
func (ctx *TickContext) SetSpeed(ticksPerRow int) error {
	if !ctx.valid() {
		return errTickContext
	}
	if ticksPerRow <= 0 {
		return errors.New("tracker: speed must be positive")
	}
	ctx.state.speed = ticksPerRow
	return nil
}

// ExtendRow sets the number of extra ticks for this row. The next row
// starts at the normal speed.
func (ctx *TickContext) ExtendRow(extraTicks int) error {
	if !ctx.valid() {
		return errTickContext
	}
	if extraTicks < 0 {
		return errors.New("tracker: extra row ticks must be nonnegative")
	}
	ctx.state.flow.extraTicks = extraTicks
	return nil
}

// JumpOrder requests an order change after the current row finishes.
func (ctx *TickContext) JumpOrder(order int) error {
	if !ctx.valid() {
		return errTickContext
	}
	if order < 0 {
		return errors.New("tracker: jump order must be nonnegative")
	}
	ctx.state.flow.jump = order
	return nil
}

// SetOrderLoopKey distinguishes visits to the same row when a replay has
// different native loop state. The key applies to subsequent row visits until
// changed. Players with StopAtOrderLoop disabled ignore it.
func (ctx *TickContext) SetOrderLoopKey(key uint64) error {
	if !ctx.valid() {
		return errTickContext
	}
	ctx.state.orderLoopKey = key
	return nil
}

// BreakPattern sets the entry row of the next or explicitly selected order.
func (ctx *TickContext) BreakPattern(row int) error {
	if !ctx.valid() {
		return errTickContext
	}
	if row < 0 {
		return errors.New("tracker: break row must be nonnegative")
	}
	ctx.state.flow.breakRow = row
	return nil
}

// LoopRow requests a return to a row of the current order.
func (ctx *TickContext) LoopRow(row int) error {
	if !ctx.valid() {
		return errTickContext
	}
	if row < 0 {
		return errors.New("tracker: loop row must be nonnegative")
	}
	ctx.state.flow.loop = row
	return nil
}

// RepeatRow extends the current row by count additional cycles of ticks.
// The replay receives tick zero again for each cycle before row flow applies.
func (ctx *TickContext) RepeatRow(count int) error {
	if !ctx.valid() {
		return errTickContext
	}
	if count < 0 {
		return errors.New("tracker: row repeat count must be nonnegative")
	}
	ctx.state.rowRepeats = count
	return nil
}

// EndSong requests the end of this pass after the current row finishes.
func (ctx *TickContext) EndSong() {
	if ctx.valid() {
		ctx.state.flow.end = true
	}
}
