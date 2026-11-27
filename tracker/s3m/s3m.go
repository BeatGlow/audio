// Package s3m loads and replays Scream Tracker 3 PCM modules.
package s3m

import (
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/internal/module"
)

// Profile is the name of the supported playback profile.
const Profile = "S3M PCM"

const channels = 32
const rows = 64

// Cell retains the fields present in an S3M pattern event.
type Cell struct {
	HasNote, HasVolume, HasEffect            bool
	Note, Instrument, Volume, Command, Param uint8
}

// Pattern contains 64 rows in native channel order.
type Pattern [rows][channels]Cell

// Sample retains the PCM instrument header and decoded sample planes.
// Lengths and loop points are in source frames.
type Sample struct {
	Name, Filename                                  string
	Type, Volume, Packing, Flags                    uint8
	Length, LoopStart, LoopEnd, C2Speed, DataOffset int64
	PCM                                             audio.Buffer[float64]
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
		Title: module.Name(h[:28]), Flags: module.U16(h[38:]), Version: module.U16(h[40:]),
		SampleFormat: module.U16(h[42:]), GlobalVolume: h[48], Speed: h[49], BPM: h[50], MasterVolume: h[51], HasPan: h[53] == 252,
	}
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
		Type: h[0], Filename: module.Name(h[1:13]), Name: module.Name(h[48:76]),
		Volume: h[28], Packing: h[30], Flags: h[31], Length: module.U32(h[16:]),
		LoopStart: module.U32(h[20:]), LoopEnd: module.U32(h[24:]), C2Speed: module.U32(h[32:]),
		DataOffset: (int64(h[13])<<16 | int64(module.U16(h[14:]))) * 16,
	}
	if s.Type == 0 {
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
				{32, &cell.HasNote, []*uint8{&cell.Note, &cell.Instrument}},
				{64, &cell.HasVolume, []*uint8{&cell.Volume}},
				{128, &cell.HasEffect, []*uint8{&cell.Command, &cell.Param}},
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
	module   *Module
	orders   []int
	channels [channels]channelState
}

// NewReplay builds the native-channel configuration and a bank of PCM instruments.
func NewReplay[T audio.Sample](m *Module) (*Replay[T], tracker.ReplayConfig[T], error) {
	var config tracker.ReplayConfig[T]
	if m == nil || m.Speed == 0 || m.BPM < 32 {
		return nil, config, errors.New("S3M replay requires a parsed song with valid timing")
	}
	orders, err := module.Orders(m.Orders, len(m.Patterns))
	if err != nil {
		return nil, config, err
	}
	config.Channels, config.VoiceLimit = channels, channels
	config.InitialTiming = tracker.TickTiming{SecondsPerTick: 2.5 / float64(m.BPM), TicksPerRow: int(m.Speed)}
	for range orders {
		config.OrderRows = append(config.OrderRows, rows)
	}
	config.Instruments = make(map[tracker.InstrumentID]synth.Instrument[T])
	for i, sample := range m.Samples {
		if sample.PCM.Samples() == 0 {
			continue
		}
		var loop *synth.SampleLoop
		if sample.Flags&1 != 0 {
			loop = &synth.SampleLoop{StartFrame: sample.LoopStart, EndFrame: sample.LoopEnd}
		}
		voice, err := module.Instrument[T](sample.PCM, int(sample.C2Speed), loop, nil, nil)
		if err != nil {
			return nil, config, fmt.Errorf("S3M instrument %d: %w", i+1, err)
		}
		config.Instruments[tracker.InstrumentID(i+1)] = voice
	}
	return &Replay[T]{module: m, orders: orders}, config, nil
}

// Reset clears channel state before a pass through the song.
func (r *Replay[T]) Reset() error {
	clear(r.channels[:])
	return nil
}

type channelState struct {
	selected       uint8
	volume         int
	period, target float64
	activeRate     int64
	effect, porta  uint8
}

// StepTick applies S3M row commands and advances regular slides.
func (r *Replay[T]) StepTick(ctx *tracker.TickContext) error {
	pos := ctx.Position()
	pattern := r.module.Orders[r.orders[pos.Order]]
	for ch, cell := range r.module.Patterns[pattern][pos.Row] {
		if r.module.ChannelSettings[ch] >= 16 {
			continue
		}
		var err error
		if pos.Tick == 0 {
			err = r.playCell(ctx, ch, cell)
		} else if cell.HasEffect {
			err = r.slide(ctx, ch, cell.Command)
		}
		if err != nil {
			return fmt.Errorf("S3M pattern %d row %d channel %d: %w", pattern, pos.Row, ch, err)
		}
	}
	return nil
}

func (r *Replay[T]) playCell(ctx *tracker.TickContext, index int, cell Cell) error {
	ch := tracker.ChannelID(index)
	state := &r.channels[index]
	if cell.HasNote && cell.Instrument != 0 && int(cell.Instrument) <= len(r.module.Samples) {
		sample := &r.module.Samples[cell.Instrument-1]
		if cell.Command != 7 || state.period == 0 {
			state.selected = cell.Instrument
		}
		state.volume = int(sample.Volume)
	}
	if cell.HasVolume && cell.Volume <= 64 {
		state.volume = int(cell.Volume)
	}
	if cell.HasEffect {
		if err := r.rowEffect(ctx, state, cell); err != nil {
			return err
		}
	}
	noteOn := cell.HasNote && cell.Note < 254
	switch {
	case cell.HasNote && cell.Note == 254:
		state.period = 0
		return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
	case noteOn && cell.Command == 7 && state.period != 0:
		state.target = notePeriod(cell.Note, state.activeRate)
	case noteOn && state.selected != 0:
		sample := &r.module.Samples[state.selected-1]
		if sample.PCM.Samples() == 0 {
			state.period = 0
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		state.activeRate = sample.C2Speed
		state.period = notePeriod(cell.Note, sample.C2Speed)
		var offset int64
		if cell.Command == 15 {
			offset = int64(state.effect) * 256
		}
		if offset >= int64(sample.PCM.Samples()) {
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		return module.TriggerAtOffset(ctx, ch, tracker.InstrumentID(state.selected),
			periodClock/state.period, r.gain(state.volume), r.pan(index), offset)
	}
	if cell.HasVolume && cell.Volume <= 64 || cell.HasNote && cell.Instrument != 0 ||
		cell.HasEffect && cell.Command == 4 && r.fastVolumeSlides() {
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), r.gain(state.volume)))
	}
	return nil
}

func (r *Replay[T]) rowEffect(ctx *tracker.TickContext, state *channelState, cell Cell) error {
	switch cell.Command {
	case 0:
	case 1:
		module.Remember(&state.effect, cell.Param)
		if state.effect != 0 {
			return ctx.SetSpeed(int(state.effect))
		}
	case 2:
		order, ok := module.ResolveOrder(r.orders, int(cell.Param))
		if !ok {
			ctx.EndSong()
			return nil
		}
		if err := ctx.JumpOrder(order); err != nil {
			return err
		}
		return ctx.BreakPattern(0)
	case 3:
		row := module.DecimalRow(cell.Param)
		if row >= rows {
			row = 0
		}
		return ctx.BreakPattern(row)
	case 4:
		module.Remember(&state.effect, cell.Param)
		up, down := state.effect>>4, state.effect&15
		if up == 15 && down > 0 && down < 15 || down == 15 && up > 0 && up < 15 {
			return fmt.Errorf("unsupported fine volume slide D%02X", state.effect)
		}
		if r.fastVolumeSlides() {
			state.volume = slideVolume(state.volume, state.effect)
		}
	case 5, 6:
		module.Remember(&state.effect, cell.Param)
		if state.effect >= 0xe0 {
			return fmt.Errorf("unsupported fine pitch slide %c%02X", 'A'+cell.Command-1, state.effect)
		}
	case 7:
		if cell.Param != 0 {
			state.porta, state.effect = cell.Param, cell.Param
		}
	case 15:
		module.Remember(&state.effect, cell.Param)
	case 20:
		if cell.Param < 32 {
			return fmt.Errorf("unsupported tempo command T%02X", cell.Param)
		}
		return ctx.SetTickDuration(2.5 / float64(cell.Param))
	default:
		return fmt.Errorf("unsupported command %02X %02X", cell.Command, cell.Param)
	}
	return nil
}

const periodClock = 1712 * 8363

func notePeriod(note uint8, sourceRate int64) float64 {
	key := int(note>>4)*12 + int(note&15)
	return periodClock / (float64(sourceRate) * math.Exp2(float64(key-48)/12))
}

func (r *Replay[T]) gain(volume int) float64 {
	return float64(volume) * float64(r.module.GlobalVolume) / (64 * 64)
}

func (r *Replay[T]) slide(ctx *tracker.TickContext, index int, command uint8) error {
	state := &r.channels[index]
	ch := tracker.ChannelID(index)
	if command == 4 {
		state.volume = slideVolume(state.volume, state.effect)
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), r.gain(state.volume)))
	}
	if state.period <= 0 {
		return nil
	}
	switch command {
	case 5:
		state.period += float64(state.effect) * 4
	case 6:
		state.period = max(state.period-float64(state.effect)*4, 1)
	case 7:
		if state.target <= 0 {
			return nil
		}
		state.period = module.ApproachPeriod(state.period, state.target, float64(state.porta)*4)
	default:
		return nil
	}
	return module.SetSourceRate(ctx, ch, periodClock/state.period)
}

func (r *Replay[T]) fastVolumeSlides() bool {
	return r.module.Flags&0x40 != 0 || r.module.Version == 0x1300
}

func slideVolume(volume int, parameter uint8) int {
	if down := int(parameter & 15); down != 0 {
		return max(volume-down, 0)
	}
	return min(volume+int(parameter>>4), 64)
}

func (r *Replay[T]) pan(index int) float64 {
	if r.module.MasterVolume&128 == 0 {
		return 0
	}
	if value := r.module.Pan[index]; r.module.HasPan && value&32 != 0 {
		return 2*float64(value&15)/15 - 1
	}
	if r.module.ChannelSettings[index] < 8 {
		return -.5
	}
	return .5
}
