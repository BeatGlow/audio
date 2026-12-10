package mtm

import (
	"errors"
	"fmt"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

const sampleRate = 8363

// ErrRenaissanceRows indicates a row count the original editor cannot load.
// [NewReplay] returns it only for an explicit [WithProfile] of [RenaissanceGUS].
var ErrRenaissanceRows = errors.New("sequencer: replay MTM: MultiTracker Renaissance requires 64 rows per pattern; use the OpenMPT profile for shorter patterns")

// Profile selects a driver and its speed and tempo policy. RenaissanceGUS
// uses separate row and effect timers and a 32-voice mixer with 64-row
// patterns. OpenMPT preserves both commands when a row sets speed and tempo.
type Profile uint8

const (
	RenaissanceGUS Profile = iota // Original Gravis UltraSound replay.
	OpenMPT                       // OpenMPT-compatible replay.
)

// Replay applies MultiTracker commands to the shared tick player.
type Replay[T audio.Sample] struct {
	song              *Module
	channels          []channelState
	gus               *gusBus
	sampleFinetune    []int8
	independentTiming bool
	clock             nativeClock
}

type channelState struct {
	native                         renaissancePitch
	sample                         uint8
	pendingSample                  uint8
	note, volumeMemory             uint8
	lastArpeggioPeriod             int
	volume                         int
	pan                            uint8
	softwarePan                    uint16
	finetune                       int8
	period, target, porta          int
	vibrato, tremolo, sampleOffset uint8
	vibratoPhase, tremoloPhase     uint8
	nativeTremoloCenter            int
	nativeTremoloActive            bool
}

type replayOptions struct {
	Profile    Profile
	profileSet bool
}

// Option adjusts how [NewReplay] builds an MTM replay.
type Option func(*replayOptions)

// WithProfile selects the driver and its timing policy. Without it, the
// replay uses [RenaissanceGUS] when it can play the module and [OpenMPT]
// otherwise. An explicit [RenaissanceGUS] returns [ErrRenaissanceRows] for a
// module that does not have 64 rows per pattern.
func WithProfile(profile Profile) Option {
	return func(o *replayOptions) { o.Profile, o.profileSet = profile, true }
}

// NewReplay builds a MultiTracker replay and its PCM instrument bank. Without
// [WithProfile] it picks the profile the media reader uses: [RenaissanceGUS]
// when the module has 64 rows per pattern and [OpenMPT] otherwise.
func NewReplay[T audio.Sample](m *Module, opts ...Option) (*Replay[T], sequencer.ReplayConfig[T], error) {
	var options replayOptions
	for _, opt := range opts {
		opt(&options)
	}
	profile := options.Profile
	if !options.profileSet && m != nil && m.Rows != trackRows {
		profile = OpenMPT
	}
	var config sequencer.ReplayConfig[T]
	if m == nil || m.Channels < 1 || m.Channels > maxChannels || m.Rows < 1 || m.Rows > trackRows || len(m.Orders) == 0 {
		return nil, config, errors.New("MTM replay requires a parsed song with playable orders")
	}
	if profile != RenaissanceGUS && profile != OpenMPT {
		return nil, config, fmt.Errorf("invalid MTM profile %d", profile)
	}
	if profile == RenaissanceGUS && m.Rows != trackRows {
		return nil, config, ErrRenaissanceRows
	}
	if err := m.validateReferences(); err != nil {
		return nil, config, err
	}
	config.Channels, config.VoiceLimit = m.Channels, m.Channels
	config.InitialTiming = sequencer.TickTiming{
		TicksPerRow:    6,
		SecondsPerTick: 2.5 / 125,
		TruncateFrames: true,
	}
	config.OrderRows = make([]int, len(m.Orders))
	for i := range config.OrderRows {
		config.OrderRows[i] = m.Rows
	}
	config.Instruments = make(map[sequencer.InstrumentID]synth.Instrument[T])
	replay := &Replay[T]{
		song:              m,
		channels:          make([]channelState, m.Channels),
		sampleFinetune:    make([]int8, len(m.Samples)),
		independentTiming: profile == OpenMPT && m.simultaneousTiming(),
	}
	if profile == RenaissanceGUS {
		var bytes int64
		for i, sample := range m.Samples {
			if sample.PCM.Frames() != 0 && sample.PCM.Channels() != 1 {
				return nil, config, fmt.Errorf("MTM sample %d must be mono", i+1)
			}
			bytes += int64(sample.PCM.Frames()) * sample.frameBytes()
		}
		if bytes > 1<<20 {
			return nil, config, errors.New("MTM sample bank exceeds 1 MiB Gravis UltraSound memory")
		}
		replay.gus = newGUSBus(m)
		config.VoiceLimit = 1
		config.Instruments[gusInstrument] = gusBusInstrument[T]{bus: replay.gus}
		return replay, config, nil
	}
	config.MixGain = 3.0 / 8 // Default MTM software mixing level in libopenmpt.
	for i, sample := range m.Samples {
		if sample.PCM.Frames() == 0 {
			continue
		}
		patch, err := module.Instrument[T](sample.PCM, sampleRate, sample.loop(), nil, nil)
		if err != nil {
			return nil, config, fmt.Errorf("MTM sample %d: %w", i+1, err)
		}
		config.Instruments[sequencer.InstrumentID(i+1)] = patch
	}
	return replay, config, nil
}

func (m *Module) validateReferences() error {
	for i, pattern := range m.Orders {
		if int(pattern) >= len(m.Patterns) {
			return fmt.Errorf("MTM order %d refers to missing pattern %d", i, pattern)
		}
	}
	for i, pattern := range m.Patterns {
		for ch, ref := range pattern[:m.Channels] {
			if int(ref) > len(m.Tracks) {
				return fmt.Errorf("MTM pattern %d channel %d refers to missing track %d", i, ch, ref)
			}
		}
	}
	return nil
}

func (m *Module) simultaneousTiming() bool {
	for _, pattern := range m.Patterns {
		for row := range m.Rows {
			var speed, tempo bool
			for _, ref := range pattern[:m.Channels] {
				cell := m.cell(ref, row)
				if cell.Effect == 15 && cell.Param > 0 {
					speed = speed || cell.Param < 32
					tempo = tempo || cell.Param >= 32
				}
			}
			if speed && tempo {
				return true
			}
		}
	}
	return false
}

func (m *Module) cell(ref uint16, row int) Cell {
	if ref == 0 {
		return Cell{}
	}
	return m.Tracks[ref-1][row]
}

func (s Sample) loop() *synth.SampleLoop {
	// The encoded end points one byte beyond the replay loop boundary.
	endByte := max(s.LoopEnd, 1) - 1
	width := s.frameBytes()
	start := s.LoopStart / width
	end := min(endByte/width, int64(s.PCM.Frames()))
	if endByte-s.LoopStart <= 4 || end <= start {
		return nil
	}
	return &synth.SampleLoop{
		StartFrame: start,
		EndFrame:   end,
	}
}

func (s Sample) frameBytes() int64 {
	return int64(max(s.Bits/8, 1))
}

// OpenMPT wraps offsets in decoded sample frames at the loop boundary.
func (s Sample) openMPTOffset(offset int64) int64 {
	if loop := s.loop(); loop != nil && offset >= loop.EndFrame {
		return loop.StartFrame + (offset-loop.StartFrame)%(loop.EndFrame-loop.StartFrame)
	}
	return offset
}

// Reset restores each channel's initial panning and clears effect memory.
func (r *Replay[T]) Reset() error {
	if r.gus != nil {
		r.gus.reset()
		r.clock.reset()
	}
	for i, sample := range r.song.Samples {
		r.sampleFinetune[i] = sample.FineTune
	}
	for i := range r.channels {
		pan := r.song.Pan[i] & 15
		r.channels[i] = channelState{
			pan:         pan,
			softwarePan: uint16(pan)*16 + 8,
		}
	}
	return nil
}

// StepTick applies row commands and advances ongoing effects in channel order.
func (r *Replay[T]) StepTick(ctx *sequencer.TickContext) error {
	if r.gus != nil {
		if err := r.gus.start(ctx); err != nil {
			return err
		}
	}
	pos := ctx.Position()
	if r.gus == nil && ctx.Frame() == 0 {
		if err := setOpenMPTTempo(ctx, 125); err != nil {
			return err
		}
	}
	firstTick := pos.Tick == 0 && ctx.RowRepeat() == 0

	pattern := r.song.Orders[pos.Order]
	for i, ref := range r.song.Patterns[pattern][:r.song.Channels] {
		cell := r.song.cell(ref, pos.Row)
		state := &r.channels[i]
		channel := sequencer.ChannelID(i)
		var err error
		if firstTick {
			err = r.playRow(ctx, channel, state, cell)
		} else {
			err = r.advanceEffects(ctx, channel, state, cell)
		}
		if err != nil {
			return fmt.Errorf("MTM pattern %d row %d channel %d: %w", pattern, pos.Row, i, err)
		}
	}
	if r.gus != nil {
		return r.clock.schedule(ctx)
	}
	return nil
}

func softwareBalance(pan uint16) (balance, gain float64) {
	// A PCM voice's stereo balance keeps one side at unity. Scale both
	// sides so the result has the linear, constant-sum OpenMPT levels.
	right := float64(pan) / 256
	left := 1 - right
	gain = max(left, right)
	return (right - left) / gain, gain
}

func (r *Replay[T]) trigger(ctx *sequencer.TickContext, ch sequencer.ChannelID, state *channelState, offset int64) error {
	if state.sample == 0 || !r.hasPitch(state) {
		return nil
	}
	if r.gus != nil {
		r.gus.trigger(ch, state, offset)
		return nil
	}
	sample := r.song.Samples[state.sample-1]
	offset = sample.openMPTOffset(offset)
	if offset >= int64(sample.PCM.Frames()) {
		return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
	}
	pan, gain := softwareBalance(state.softwarePan)
	return module.TriggerAtOffset(
		ctx,
		ch,
		sequencer.InstrumentID(state.sample),
		sourceHz(state.period),
		gain*float64(state.volume)/64,
		pan,
		offset,
	)
}

func (r *Replay[T]) hasPitch(state *channelState) bool {
	if r.gus != nil {
		return state.native.rate != 0
	}
	return state.period != 0
}
