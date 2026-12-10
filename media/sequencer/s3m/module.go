package s3m

import (
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/opl"
)

// ProfileName is the name of the supported playback profile.
const ProfileName = "S3M PCM and melodic AdLib"

const channels = 32
const rows = 64

// Cell retains the fields present in an S3M pattern event.
type Cell struct {
	HasNote, HasVolume, HasEffect            bool
	Note, Instrument, Volume, Command, Param uint8
}

// Pattern contains 64 rows in native channel order.
type Pattern [rows][channels]Cell

// Sample retains the instrument header and decoded PCM planes or AdLib patch.
// Lengths and loop points are in source frames.
type Sample struct {
	Name, Filename                                  string
	Type, Volume, Packing, Flags                    uint8
	Length, LoopStart, LoopEnd, C2Speed, DataOffset int64
	PCM                                             audio.Buffer[float64]
	AdLib                                           [12]uint8
}

// Module contains native orders, channel settings, timing and PCM.
type Module struct {
	Title                                  string
	Flags, Version, SampleFormat           int
	GlobalVolume, Speed, BPM, MasterVolume uint8
	ChannelSettings, Pan                   [channels]uint8
	HasPan                                 bool
	Orders                                 []uint8
	PlayableOrders                         []int
	Patterns                               []Pattern
	Samples                                []Sample
	gusVoices                              uint8
}

// Load reads a module of at most 256 MiB.
func Load(r io.Reader) (*Module, error) {
	data, err := module.Read(r)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse validates S3M orders, packed patterns and uncompressed PCM instruments.
func Parse(data []byte) (*Module, error) {
	if len(data) > module.MaxFileSize {
		return nil, errors.New("S3M file exceeds 256 MiB")
	}
	h, err := module.Span(data, 0, 96)
	if err != nil {
		return nil, err
	}
	if string(h[44:48]) != "SCRM" || h[29] != 16 {
		return nil, errors.New("invalid S3M signature or file type")
	}
	orderCount, sampleCount, patternCount := module.U16(h[32:]), module.U16(h[34:]), module.U16(h[36:])
	m := &Module{
		Title:        module.Name(h[:28]),
		Flags:        module.U16(h[38:]),
		Version:      module.U16(h[40:]),
		SampleFormat: module.U16(h[42:]),
		GlobalVolume: h[48],
		Speed:        h[49],
		BPM:          h[50],
		MasterVolume: h[51],
		HasPan:       h[53] == 252,
	}
	m.gusVoices = h[52]
	if orderCount < 1 || orderCount > 256 || sampleCount > 99 || patternCount > 100 ||
		m.GlobalVolume > 64 || m.Speed == 0 || m.BPM < 32 || m.SampleFormat < 1 || m.SampleFormat > 2 {
		return nil, errors.New("invalid S3M counts, timing or PCM format")
	}
	copy(m.ChannelSettings[:], h[64:])
	tableSize := orderCount + 2*(sampleCount+patternCount)
	if m.HasPan {
		tableSize += channels
	}
	tables, err := module.Span(data, 96, int64(tableSize))
	if err != nil {
		return nil, err
	}
	m.Orders = append([]uint8(nil), tables[:orderCount]...)
	m.PlayableOrders, err = module.Orders(m.Orders, patternCount)
	if err != nil {
		return nil, err
	}
	if m.HasPan {
		copy(m.Pan[:], tables[tableSize-channels:])
	}
	m.Samples = make([]Sample, sampleCount)
	budget := module.MaxPCMValues
	for i := range m.Samples {
		offset := paragraph(tables[orderCount+2*i:])
		if offset == 0 {
			continue
		}
		m.Samples[i], err = readSample(data, offset, m.SampleFormat == 1, &budget)
		if err != nil {
			return nil, fmt.Errorf("S3M instrument %d: %w", i+1, err)
		}
	}
	m.Patterns = make([]Pattern, patternCount)
	for i := range m.Patterns {
		offset := paragraph(tables[orderCount+2*(sampleCount+i):])
		if offset != 0 {
			if err := readPattern(data, offset, &m.Patterns[i]); err != nil {
				return nil, fmt.Errorf("S3M pattern %d: %w", i, err)
			}
		}
	}
	return m, nil
}

func paragraph(data []byte) int64 { return int64(module.U16(data)) * 16 }

func readSample(data []byte, offset int64, signed bool, budget *int64) (Sample, error) {
	h, err := module.Span(data, offset, 80)
	if err != nil {
		return Sample{}, err
	}
	s := Sample{
		Type:       h[0],
		Filename:   module.Name(h[1:13]),
		Name:       module.Name(h[48:76]),
		Volume:     h[28],
		Packing:    h[30],
		Flags:      h[31],
		Length:     module.U32(h[16:]),
		LoopStart:  module.U32(h[20:]),
		LoopEnd:    module.U32(h[24:]),
		C2Speed:    module.U32(h[32:]),
		DataOffset: (int64(h[13])<<16 | int64(module.U16(h[14:]))) * 16,
	}
	if s.Type == 0 {
		return s, nil
	}
	if s.Type >= 2 && s.Type <= 7 {
		if string(h[76:]) != "SCRI" {
			return s, errors.New("invalid AdLib instrument signature")
		}
		copy(s.AdLib[:], h[16:28])
		return s, nil
	}
	if s.Type != 1 || string(h[76:]) != "SCRS" || s.Packing != 0 || s.Flags&^7 != 0 {
		return s, errors.New("instrument is outside the uncompressed S3M PCM profile")
	}
	if s.Volume > 64 || s.Length > 0 && (s.C2Speed == 0 || s.DataOffset == 0) {
		return s, errors.New("invalid PCM volume, rate or offset")
	}
	if s.Flags&1 != 0 {
		if _, err := module.Loop(s.LoopStart, s.LoopEnd, s.Length, false); err != nil {
			return s, err
		}
	}
	if s.Length == 0 {
		return s, nil
	}
	planes, width := 1, 1
	if s.Flags&2 != 0 {
		planes = 2
	}
	if s.Flags&4 != 0 {
		width = 2
	}
	if err := module.ReservePCM(budget, s.Length*int64(planes)); err != nil {
		return s, err
	}
	s.PCM, err = module.PCM(data, s.DataOffset, s.Length, planes, width, signed, false, false)
	return s, err
}

func readPattern(data []byte, offset int64, pattern *Pattern) error {
	h, err := module.Span(data, offset, 2)
	if err != nil {
		return err
	}
	packed, err := module.Span(data, offset+2, int64(module.U16(h))-2)
	if err != nil {
		return err
	}
	for row := range pattern {
		for {
			if len(packed) == 0 {
				return fmt.Errorf("missing row %d terminator", row)
			}
			token := packed[0]
			packed = packed[1:]
			if token == 0 {
				break
			}
			cell := &pattern[row][token&31]
			for _, field := range []struct {
				mask    uint8
				present *bool
				dest    []*uint8
			}{
				{
					32,
					&cell.HasNote,
					[]*uint8{&cell.Note, &cell.Instrument},
				},
				{
					64,
					&cell.HasVolume,
					[]*uint8{&cell.Volume},
				},
				{
					128,
					&cell.HasEffect,
					[]*uint8{&cell.Command, &cell.Param},
				},
			} {
				if token&field.mask == 0 {
					continue
				}
				if len(packed) < len(field.dest) {
					return fmt.Errorf("truncated cell in row %d", row)
				}
				*field.present = true
				for _, value := range field.dest {
					*value, packed = packed[0], packed[1:]
				}
			}
			if cell.HasNote && cell.Note < 254 && (cell.Note&15 > 11 || cell.Note>>4 > 9) {
				return fmt.Errorf("invalid note %02X in row %d", cell.Note, row)
			}
		}
	}
	if len(packed) != 0 {
		return errors.New("unexpected bytes after the last pattern row")
	}
	return nil
}

// Replay implements the S3M PCM profile.
type Replay[T audio.Sample] struct {
	module                *Module
	orders                []int
	channels              [channels]channelState
	clock                 Clock
	random                uint32
	global                uint8
	order, loopRow, loops int
	rowDelay              int
	flow                  patternFlow
	enteredRows           [256][rows]bool
	jumpPending           bool
	oplStarted            bool
	oplRegisters          [256]uint8
	hardware              *hardwarePCM
}

// Clock selects the timing and mixer used for S3M playback.
type Clock uint8

const (
	IdealClock        Clock = iota // Continuous tracker tempo.
	SoundBlasterClock              // Original Sound Blaster Pro DMA timing and mixer.
	GravisClock                    // Original Gravis UltraSound timer and mixer.
)

type replayOptions struct {
	Clock Clock
}

// Option adjusts how [NewReplay] builds an S3M replay.
type Option func(*replayOptions)

// WithClock selects the timing and mixer. The default is [IdealClock].
func WithClock(clock Clock) Option {
	return func(o *replayOptions) { o.Clock = clock }
}

// NewReplay builds an S3M replay: the native-channel configuration and a bank
// of PCM instruments, with the selected timing and mixer.
func NewReplay[T audio.Sample](m *Module, opts ...Option) (*Replay[T], sequencer.ReplayConfig[T], error) {
	var options replayOptions
	for _, opt := range opts {
		opt(&options)
	}
	clock := options.Clock
	var config sequencer.ReplayConfig[T]
	if m == nil || m.Speed == 0 || m.BPM < 32 {
		return nil, config, errors.New("S3M replay requires a parsed song with valid timing")
	}
	if clock > GravisClock {
		return nil, config, errors.New("invalid S3M clock")
	}
	orders, err := module.Orders(m.Orders, len(m.Patterns))
	if err != nil {
		return nil, config, err
	}
	config.Channels, config.VoiceLimit = channels, channels
	r := &Replay[T]{
		module: m,
		orders: orders,
		clock:  clock,
		global: m.GlobalVolume,
	}
	bpm := int(m.BPM)
	if clock != IdealClock && bpm <= 32 {
		bpm = 125
	}
	config.InitialTiming = sequencer.TickTiming{
		SecondsPerTick: r.secondsPerTick(bpm),
		TicksPerRow:    int(m.Speed),
		TruncateFrames: clock != IdealClock,
	}
	for range orders {
		config.OrderRows = append(config.OrderRows, rows)
	}
	config.Instruments = make(map[sequencer.InstrumentID]synth.Instrument[T])
	for _, setting := range m.ChannelSettings {
		if isOPL(setting) {
			config.Channels++
			config.VoiceLimit++
			config.Instruments[oplInstrument] = synth.OPL[T]{Variant: opl.YM3812}
			break
		}
	}
	if clock != IdealClock {
		r.hardware = newHardwarePCM(m, clock)
		if clock == SoundBlasterClock {
			config.InitialTiming.SecondsPerTick = r.secondsPerTick(bpm)
		}
		config.Channels = int(hardwareChannelID) + 1
		config.VoiceLimit++
		config.Instruments[hardwareInstrumentID] = hardwareInstrument[T]{r.hardware}
		return r, config, nil
	}
	for i, sample := range m.Samples {
		if sample.PCM.Frames() == 0 {
			continue
		}
		var loop *synth.SampleLoop
		if sample.Flags&1 != 0 {
			loop = &synth.SampleLoop{
				StartFrame: sample.LoopStart,
				EndFrame:   sample.LoopEnd,
			}
		}
		voice, err := module.Instrument[T](sample.PCM, int(sample.C2Speed), loop, nil, nil)
		if err != nil {
			return nil, config, fmt.Errorf("S3M instrument %d: %w", i+1, err)
		}
		config.Instruments[sequencer.InstrumentID(i+1)] = voice
	}
	return r, config, nil
}

// Reset clears channel state before a pass through the song.
func (r *Replay[T]) Reset() error {
	clear(r.channels[:])
	r.random = 0
	r.global = r.module.GlobalVolume
	r.order, r.loopRow, r.loops = -1, 0, 0
	r.rowDelay = 0
	r.flow = patternFlow{}
	clear(r.enteredRows[:])
	r.jumpPending = false
	r.oplStarted = false
	clear(r.oplRegisters[:])
	if r.hardware != nil {
		r.hardware.reset()
	}
	return nil
}

type channelState struct {
	selected       uint8
	volume         int
	baseVolume     int
	period, target float64
	activeRate     int64
	effect, porta  uint8
	commandParam   uint8
	offset         uint8
	startOffset    int
	playedPeriod   float64
	glissando      bool
	retrigger      int
	note           uint8
	vibrato        uint8
	phase          uint8
	vibratoWave    uint8
	tremoloWave    uint8
	tremorTicks    uint8
	tremorOn       bool
	modulated      bool
	pan            uint8
	hasPan         bool
}

// StepTick applies S3M row commands and advances regular slides.
func (r *Replay[T]) StepTick(ctx *sequencer.TickContext) error {
	pos := ctx.Position()
	if r.hardware != nil && !r.hardware.started {
		if _, err := ctx.StartVoice(hardwareChannelID, hardwareInstrumentID, synth.Trigger{Gain: 1}, sequencer.CutPrior); err != nil {
			return err
		}
		r.hardware.started = true
	}
	if pos.Order != r.order || r.jumpPending && pos.Tick == 0 && ctx.RowRepeat() == 0 {
		r.order, r.loopRow, r.loops = pos.Order, 0, 0
		r.random = 0
		r.jumpPending = false
	}
	if pos.Tick == 0 && ctx.RowRepeat() == 0 {
		r.rowDelay = 0
		r.enteredRows[pos.Order][pos.Row] = true
	}
	r.random = (r.random*0xcdef)>>16 + 0x1727
	pattern := r.module.Orders[r.orders[pos.Order]]
	for ch, cell := range r.module.Patterns[pattern][pos.Row] {
		if r.module.ChannelSettings[ch] >= 25 {
			continue
		}
		var err error
		if pos.Tick == 0 {
			if cell.HasEffect {
				err = r.rowEffect(ctx, &r.channels[ch], cell)
			} else {
				r.channels[ch].retrigger = 0
			}
			if err == nil && ctx.RowRepeat() == 0 && (cell.Command != 19 || cell.Param>>4 != 13) {
				err = r.playCell(ctx, ch, cell)
			}
		}
		if err == nil && cell.HasEffect {
			err = r.slide(ctx, ch, cell.Command)
		}
		if err != nil {
			return fmt.Errorf("S3M pattern %d row %d channel %d: %w", pattern, pos.Row, ch, err)
		}
	}
	if r.hardware != nil && r.hardware.gus != nil {
		r.hardware.gus.update()
	}
	if pos.Tick == 0 {
		return r.finishRowCommands(ctx)
	}
	return nil
}

func (r *Replay[T]) playCell(ctx *sequencer.TickContext, index int, cell Cell) error {
	if isOPL(r.module.ChannelSettings[index]) {
		return r.playOPLCell(ctx, index, cell)
	}
	if r.hardware != nil {
		r.playHardwareCell(index, cell)
		return nil
	}
	ch := sequencer.ChannelID(index)
	state := &r.channels[index]
	if cell.HasNote && cell.Instrument != 0 && int(cell.Instrument) <= len(r.module.Samples) {
		sample := &r.module.Samples[cell.Instrument-1]
		if !tonePortamento(cell.Command) || state.period == 0 {
			state.selected = cell.Instrument
		}
		state.volume = int(sample.Volume)
		state.baseVolume = state.volume
	}
	if cell.HasVolume && cell.Volume <= 64 {
		state.volume = int(cell.Volume)
		state.baseVolume = state.volume
	}
	noteOn := cell.HasNote && cell.Note < 254
	if noteOn {
		state.note = cell.Note
	}
	switch {
	case cell.HasNote && cell.Note == 254:
		state.period = 0
		state.volume = 0
		return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
	case noteOn && tonePortamento(cell.Command) && state.period != 0:
		state.target = r.samplePeriod(cell.Note, state.activeRate)
	case noteOn && state.selected != 0:
		sample := &r.module.Samples[state.selected-1]
		if sample.PCM.Frames() == 0 {
			state.period = 0
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		state.activeRate = sample.C2Speed
		state.period = r.samplePeriod(cell.Note, sample.C2Speed)
		state.target = state.period
		state.phase = 0
		state.modulated = false
		var offset int64
		if cell.Command == 15 {
			offset = int64(state.offset) * 256
		}
		if offset >= int64(sample.PCM.Frames()) {
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		return module.TriggerAtOffset(ctx, ch, sequencer.InstrumentID(state.selected),
			r.sourceRate(state.period), r.gain(state.volume), r.pan(index), offset)
	}
	if state.period > 0 && state.modulated && (cell.Command == 0 || cell.Command == 4) {
		state.modulated = false
		if err := r.applyPeriod(ctx, index, state.period); err != nil {
			return err
		}
	}
	if cell.HasVolume && cell.Volume <= 64 || cell.HasNote && cell.Instrument != 0 {
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), r.gain(state.volume)))
	}
	return nil
}

func (r *Replay[T]) secondsPerTick(bpm int) float64 {
	switch r.clock {
	case SoundBlasterClock:
		mixerRate := 43478
		if r.module.MasterVolume&128 != 0 {
			mixerRate = 22000
		}
		if r.hardware != nil {
			mixerRate = int(r.hardware.nominalRate())
		}
		samples := mixerRate * 125 / (bpm * 50)
		return float64(samples) / float64(mixerRate)
	case GravisClock:
		ticks := max(19, bpm*50/125)
		divisor := 1193180 / ticks
		return float64(divisor) / (157500000.0 / 132)
	default:
		return 2.5 / float64(bpm)
	}
}

const periodClock = 1712 * 8363

func notePeriod(note uint8, sourceRate int64) float64 {
	key := int(note>>4)*12 + int(note&15)
	return periodClock / (float64(sourceRate) * math.Exp2(float64(key-48)/12))
}

func (r *Replay[T]) samplePeriod(note uint8, rate int64) float64 {
	if r.clock == IdealClock {
		return notePeriod(note, rate)
	}
	return nativePeriod(note, min(rate, 65535))
}

func (r *Replay[T]) sourceRate(period float64) float64 {
	if r.clock == IdealClock {
		return periodClock / max(period, 1)
	}
	lower, upper := r.periodLimits()
	return float64(14317056 / int(min(max(period, lower), upper)))
}

func (r *Replay[T]) periodLimits() (lower, upper float64) {
	if r.module.Flags&16 != 0 {
		return 453, 3424
	}
	return 64, 32767
}

func (r *Replay[T]) gain(volume int) float64 {
	return float64(volume) * float64(r.global) / (64 * 64)
}

func (r *Replay[T]) pan(index int) float64 {
	if r.module.MasterVolume&128 == 0 {
		return 0
	}
	if state := &r.channels[index]; state.hasPan {
		return 2*float64(state.pan)/15 - 1
	}
	if value := r.module.Pan[index]; r.module.HasPan && value&32 != 0 {
		return 2*float64(value&15)/15 - 1
	}
	if r.module.ChannelSettings[index] < 8 {
		return -.5
	}
	return .5
}
