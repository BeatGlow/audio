// Package it loads and replays Impulse Tracker modules in PCM sample mode.
package it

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
const Profile = "IT PCM sample mode"

const channels = 64

// Cell retains the resolved note, instrument, volume-column, and command
// fields. Mask carries the native packing bits, including reuse flags.
type Cell struct {
	Mask, Note, Instrument, Volume, Command, Param uint8
}

// Pattern stores rows in native channel order.
type Pattern [][channels]Cell

// Sample retains the sample-mode PCM header and decoded sample planes.
// Lengths and loop points are in source frames.
type Sample struct {
	Name, Filename                                                            string
	GlobalVolume, Flags, Volume, Convert, Pan                                 uint8
	Length, LoopStart, LoopEnd, C5Speed, SustainStart, SustainEnd, DataOffset int64
	VibratoSpeed, VibratoDepth, VibratoRate, VibratoType                      uint8
	PCM                                                                       audio.Buffer[float64]
}

// Module contains the native order table, timing, channel settings and samples.
type Module struct {
	Title, Message                                                   string
	CreatedVersion, CompatibleVersion, Flags, Special                int
	HighlightMinor, HighlightMajor                                   uint8
	GlobalVolume, MixVolume, Speed, BPM, Separation, PitchWheelDepth uint8
	ChannelPan, ChannelVolume                                        [channels]uint8
	Orders                                                           []uint8
	PlayableOrders                                                   []int
	InstrumentOffsets                                                []int64
	Patterns                                                         []Pattern
	Samples                                                          []Sample
}

// Load reads a module of at most 256 MiB.
func Load(r io.Reader) (*Module, error) {
	data, err := module.Read(r)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse validates IT sample-mode orders, packed patterns and PCM.
func Parse(data []byte) (*Module, error) {
	if len(data) > module.MaxFileSize {
		return nil, errors.New("IT file exceeds 256 MiB")
	}
	h, err := module.Span(data, 0, 192)
	if err != nil {
		return nil, err
	}
	if string(h[:4]) != "IMPM" {
		return nil, errors.New("invalid IT signature")
	}
	orderCount, instrumentCount, sampleCount, patternCount := module.U16(h[32:]), module.U16(h[34:]), module.U16(h[36:]), module.U16(h[38:])
	m := &Module{
		Title:             module.Name(h[4:30]),
		HighlightMinor:    h[30],
		HighlightMajor:    h[31],
		CreatedVersion:    module.U16(h[40:]),
		CompatibleVersion: module.U16(h[42:]),
		Flags:             module.U16(h[44:]),
		Special:           module.U16(h[46:]),
		GlobalVolume:      h[48],
		MixVolume:         h[49],
		Speed:             h[50],
		BPM:               h[51],
		Separation:        h[52],
		PitchWheelDepth:   h[53],
	}
	if orderCount < 1 || orderCount > 256 || instrumentCount > 256 || sampleCount > 256 || patternCount > 240 ||
		m.GlobalVolume > 128 || m.Speed == 0 || m.BPM < 32 || m.Separation > 128 {
		return nil, errors.New("invalid IT counts, timing or global levels")
	}
	if m.Flags&4 != 0 {
		return nil, errors.New("instrument mode is outside the IT PCM sample-mode profile")
	}
	copy(m.ChannelPan[:], h[64:128])
	copy(m.ChannelVolume[:], h[128:192])
	for i, volume := range m.ChannelVolume {
		pan := m.ChannelPan[i] & 127
		if m.ChannelPan[i]&128 == 0 && (volume > 64 || pan > 64 && pan != 100) {
			return nil, fmt.Errorf("invalid IT channel %d volume or pan", i)
		}
	}
	if size := module.U16(h[54:]); m.Special&1 != 0 && size != 0 {
		message, err := module.Span(data, module.U32(h[56:]), int64(size))
		if err != nil {
			return nil, fmt.Errorf("IT message: %w", err)
		}
		m.Message = module.Name(message)
	}
	tables, err := module.Span(data, 192, int64(orderCount+4*(instrumentCount+sampleCount+patternCount)))
	if err != nil {
		return nil, err
	}
	m.Orders = append([]uint8(nil), tables[:orderCount]...)
	m.PlayableOrders, err = module.Orders(m.Orders, patternCount)
	if err != nil {
		return nil, err
	}
	pointers := tables[orderCount:]
	m.InstrumentOffsets = make([]int64, instrumentCount)
	for i := range m.InstrumentOffsets {
		m.InstrumentOffsets[i] = module.U32(pointers)
		pointers = pointers[4:]
	}
	m.Samples = make([]Sample, sampleCount)
	budget := module.MaxPCMValues
	for i := range m.Samples {
		offset := module.U32(pointers)
		pointers = pointers[4:]
		if offset == 0 {
			continue
		}
		m.Samples[i], err = readSample(data, offset, &budget)
		if err != nil {
			return nil, fmt.Errorf("IT sample %d: %w", i+1, err)
		}
	}
	m.Patterns = make([]Pattern, patternCount)
	for i := range m.Patterns {
		offset := module.U32(pointers)
		pointers = pointers[4:]
		m.Patterns[i], err = readPattern(data, offset)
		if err != nil {
			return nil, fmt.Errorf("IT pattern %d: %w", i, err)
		}
	}
	return m, nil
}

func readSample(data []byte, offset int64, budget *int64) (Sample, error) {
	h, err := module.Span(data, offset, 80)
	if err != nil {
		return Sample{}, err
	}
	if string(h[:4]) != "IMPS" {
		return Sample{}, errors.New("invalid sample signature")
	}
	s := Sample{
		Name:         module.Name(h[20:46]),
		Filename:     module.Name(h[4:16]),
		GlobalVolume: h[17],
		Flags:        h[18],
		Volume:       h[19],
		Convert:      h[46],
		Pan:          h[47],
		Length:       module.U32(h[48:]),
		LoopStart:    module.U32(h[52:]),
		LoopEnd:      module.U32(h[56:]),
		C5Speed:      module.U32(h[60:]),
		SustainStart: module.U32(h[64:]),
		SustainEnd:   module.U32(h[68:]),
		DataOffset:   module.U32(h[72:]),
		VibratoSpeed: h[76],
		VibratoDepth: h[77],
		VibratoRate:  h[78],
		VibratoType:  h[79],
	}
	if s.GlobalVolume > 64 || s.Volume > 64 || s.Pan&128 != 0 && s.Pan&127 > 64 {
		return s, errors.New("invalid PCM volume or pan")
	}
	if s.Flags&1 == 0 || s.Length == 0 {
		return s, nil
	}
	if s.Convert&^7 != 0 {
		return s, errors.New("unsupported IT PCM sample conversion flags")
	}
	if s.C5Speed == 0 || s.DataOffset == 0 {
		return s, errors.New("invalid PCM rate or offset")
	}
	if _, _, err := s.loops(); err != nil {
		return s, err
	}
	planes, width := 1, 1
	if s.Flags&4 != 0 {
		planes = 2
	}
	if s.Flags&2 != 0 {
		width = 2
	}
	if err := module.ReservePCM(budget, s.Length*int64(planes)); err != nil {
		return s, err
	}
	if s.Flags&8 != 0 {
		s.PCM, err = compressedPCM(data, s.DataOffset, s.Length, planes, width, s.Convert&1 != 0, s.Convert&4 != 0)
	} else {
		s.PCM, err = module.PCM(
			data,
			s.DataOffset,
			s.Length,
			planes,
			width,
			s.Convert&1 != 0,
			s.Convert&4 != 0,
			s.Convert&2 != 0,
		)
	}
	return s, err
}

func (s Sample) loops() (loop, sustain *synth.SampleLoop, err error) {
	if s.Flags&16 != 0 {
		loop, err = module.Loop(s.LoopStart, s.LoopEnd, s.Length, s.Flags&64 != 0)
		if err != nil {
			return nil, nil, err
		}
	}
	if s.Flags&32 != 0 {
		sustain, err = module.Loop(s.SustainStart, s.SustainEnd, s.Length, s.Flags&128 != 0)
	}
	return loop, sustain, err
}

func readPattern(data []byte, offset int64) (Pattern, error) {
	if offset == 0 {
		return make(Pattern, 64), nil
	}
	h, err := module.Span(data, offset, 8)
	if err != nil {
		return nil, err
	}
	rows := module.U16(h[2:])
	if rows < 1 || rows > 200 {
		return nil, fmt.Errorf("invalid row count %d", rows)
	}
	packed, err := module.Span(data, offset+8, int64(module.U16(h)))
	if err != nil {
		return nil, err
	}
	pattern := make(Pattern, rows)
	var previous [channels]Cell
	var mask [channels]uint8
	for row := range pattern {
		for {
			if len(packed) == 0 {
				return nil, fmt.Errorf("missing row %d terminator", row)
			}
			token := packed[0]
			packed = packed[1:]
			if token == 0 {
				break
			}
			channel := (token & 127) - 1
			if channel >= channels {
				return nil, fmt.Errorf("invalid channel token %02X in row %d", token, row)
			}
			if token&128 != 0 {
				if len(packed) == 0 {
					return nil, fmt.Errorf("missing channel mask in row %d", row)
				}
				mask[channel], packed = packed[0], packed[1:]
			}
			cell := &pattern[row][channel]
			memory := &previous[channel]
			for i, field := range []struct{ dest, last []*uint8 }{
				{
					[]*uint8{&cell.Note},
					[]*uint8{&memory.Note},
				},
				{
					[]*uint8{&cell.Instrument},
					[]*uint8{&memory.Instrument},
				},
				{
					[]*uint8{&cell.Volume},
					[]*uint8{&memory.Volume},
				},
				{
					[]*uint8{&cell.Command, &cell.Param},
					[]*uint8{&memory.Command, &memory.Param},
				},
			} {
				if reuse := uint8(1 << (i + 4)); mask[channel]&reuse != 0 && memory.Mask&(1<<i) != 0 {
					cell.Mask |= reuse
					for j, dest := range field.dest {
						*dest = *field.last[j]
					}
				}
				if mask[channel]&(1<<i) == 0 {
					continue
				}
				if len(packed) < len(field.dest) {
					return nil, fmt.Errorf("truncated cell in row %d", row)
				}
				cell.Mask |= 1 << i
				memory.Mask |= 1 << i
				for j, dest := range field.dest {
					*dest, *field.last[j], packed = packed[0], packed[0], packed[1:]
				}
			}
		}
	}
	if len(packed) != 0 {
		return nil, errors.New("unexpected bytes after the last pattern row")
	}
	return pattern, nil
}

func (c Cell) has(field uint8) bool { return c.Mask&(field|field<<4) != 0 }

type channelState struct {
	selected, sampleVolume                          uint8
	volume                                          int
	pan                                             float64
	period, target                                  float64
	activeRate                                      int64
	pitch, porta, offset, volumeSlide, columnVolume uint8
}

// Replay implements the IT PCM sample-mode profile.
type Replay[T audio.Sample] struct {
	module   *Module
	orders   []int
	channels [channels]channelState
}

// NewReplay builds the native-channel configuration and bank of PCM samples.
func NewReplay[T audio.Sample](m *Module) (*Replay[T], tracker.ReplayConfig[T], error) {
	var config tracker.ReplayConfig[T]
	if m == nil || m.Flags&4 != 0 || m.Speed == 0 || m.BPM < 32 {
		return nil, config, errors.New("IT replay requires a parsed sample-mode song with valid timing")
	}
	orders, err := module.Orders(m.Orders, len(m.Patterns))
	if err != nil {
		return nil, config, err
	}
	config.Channels, config.VoiceLimit = channels, channels
	config.InitialTiming = tracker.TickTiming{
		SecondsPerTick: 2.5 / float64(m.BPM),
		TicksPerRow:    int(m.Speed),
	}
	for _, order := range orders {
		rows := len(m.Patterns[m.Orders[order]])
		if rows == 0 {
			return nil, config, fmt.Errorf("IT order %d refers to an empty pattern", order)
		}
		config.OrderRows = append(config.OrderRows, rows)
	}
	config.Instruments = make(map[tracker.InstrumentID]synth.Instrument[T])
	for i, sample := range m.Samples {
		if sample.PCM.Samples() == 0 {
			continue
		}
		loop, sustain, err := sample.loops()
		if err != nil {
			return nil, config, fmt.Errorf("IT sample %d: %w", i+1, err)
		}
		// Key-off leaves the sustain loop without stopping sample-mode PCM.
		// A normal loop continues until a cut, a new note, or the song ends.
		envelope := synth.PointEnvelope{Points: []synth.EnvelopePoint{{Value: 1}}}
		voice, err := module.Instrument[T](sample.PCM, int(sample.C5Speed), loop, sustain, envelope)
		if err != nil {
			return nil, config, fmt.Errorf("IT sample %d: %w", i+1, err)
		}
		config.Instruments[tracker.InstrumentID(i+1)] = voice
	}
	return &Replay[T]{
		module: m,
		orders: orders,
	}, config, nil
}

// Reset restores the header's channel state before a pass through the song.
func (r *Replay[T]) Reset() error {
	clear(r.channels[:])
	for i := range r.channels {
		if pan := r.module.ChannelPan[i]; r.module.Flags&1 != 0 && pan <= 64 {
			r.channels[i].pan = float64(pan)/32 - 1
		}
	}
	return nil
}

// StepTick applies IT sample-mode row commands and later-tick slides.
func (r *Replay[T]) StepTick(ctx *tracker.TickContext) error {
	pos := ctx.Position()
	pattern := r.module.Orders[r.orders[pos.Order]]
	for ch, cell := range r.module.Patterns[pattern][pos.Row] {
		if cell.Mask == 0 || r.module.ChannelPan[ch]&128 != 0 {
			continue
		}
		var err error
		if pos.Tick == 0 {
			err = r.playCell(ctx, ch, cell)
		} else {
			err = r.slide(ctx, ch, cell)
		}
		if err != nil {
			return fmt.Errorf("IT pattern %d row %d channel %d: %w", pattern, pos.Row, ch, err)
		}
	}
	return nil
}

func (r *Replay[T]) playCell(ctx *tracker.TickContext, index int, cell Cell) error {
	ch := tracker.ChannelID(index)
	state := &r.channels[index]
	noteOn := cell.has(1) && cell.Note < 120
	volumeCommand, volumeParam := cell.volumeEffect()
	tonePorta := cell.has(8) && cell.Command == 7 || volumeCommand == 7
	instrumentChange := cell.has(2) && cell.Instrument != 0
	if instrumentChange && (!tonePorta || state.period == 0) {
		state.selected = cell.Instrument
	}
	var sample *Sample
	if state.selected != 0 && int(state.selected) <= len(r.module.Samples) {
		sample = &r.module.Samples[state.selected-1]
	}
	gainChange, panChange := instrumentChange, false
	if sample != nil && (instrumentChange || noteOn && !tonePorta) {
		state.volume = int(sample.Volume)
		state.sampleVolume = sample.GlobalVolume
		if sample.Pan&128 != 0 {
			state.pan = float64(sample.Pan&127)/32 - 1
			panChange = true
		}
	}
	if cell.has(4) {
		switch {
		case cell.Volume <= 64:
			state.volume, gainChange = int(cell.Volume), true
		case cell.Volume >= 128 && cell.Volume <= 192:
			state.pan, panChange = float64(int(cell.Volume)-160)/32, true
		case volumeCommand == 4:
			module.Remember(&state.columnVolume, volumeParam)
		case volumeCommand != 0:
			r.rememberPitch(state, volumeCommand, volumeParam)
		default:
			return fmt.Errorf("unsupported volume-column command %02X", cell.Volume)
		}
	}
	if cell.has(8) {
		if err := r.rowEffect(ctx, state, cell); err != nil {
			return err
		}
	}
	if cell.has(1) {
		switch {
		case cell.Note == 254:
			state.period = 0
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		case cell.Note == 255:
			return module.Emit(ctx, ch, synth.ReleaseAt(ctx.Frame()))
		case !noteOn:
			return fmt.Errorf("unsupported special note %02X", cell.Note)
		}
	}
	pan := state.pan * float64(r.module.Separation) / 128
	if r.module.Flags&1 == 0 {
		pan = 0
	}
	if noteOn && tonePorta && state.period != 0 {
		state.target = r.notePeriod(cell.Note, state.activeRate)
	} else if noteOn {
		if sample == nil || sample.PCM.Samples() == 0 {
			state.period = 0
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		state.activeRate = sample.C5Speed
		state.period = r.notePeriod(cell.Note, sample.C5Speed)
		var offset int64
		if cell.has(8) && cell.Command == 15 {
			offset = int64(state.offset) * 256
		}
		if offset >= int64(sample.PCM.Samples()) {
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		return module.TriggerAtOffset(ctx, ch, tracker.InstrumentID(state.selected),
			r.sourceRate(state.period), r.gain(index), pan, offset)
	}
	if panChange {
		if err := module.Emit(ctx, ch, synth.SetPanAt(ctx.Frame(), pan)); err != nil {
			return err
		}
	}
	if gainChange {
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), r.gain(index)))
	}
	return nil
}

func (r *Replay[T]) rowEffect(ctx *tracker.TickContext, state *channelState, cell Cell) error {
	switch cell.Command {
	case 0:
	case 1:
		if cell.Param != 0 {
			return ctx.SetSpeed(int(cell.Param))
		}
	case 2:
		order, ok := module.ResolveOrder(r.orders, int(cell.Param))
		if !ok {
			ctx.EndSong()
			return nil
		}
		return ctx.JumpOrder(order)
	case 3:
		if cell.Param >= 200 {
			return ctx.BreakPattern(0)
		}
		return ctx.BreakPattern(int(cell.Param))
	case 4:
		module.Remember(&state.volumeSlide, cell.Param)
		up, down := state.volumeSlide>>4, state.volumeSlide&15
		if up == 15 && down > 0 && down < 15 || down == 15 && up > 0 && up < 15 {
			return fmt.Errorf("unsupported fine volume slide D%02X", state.volumeSlide)
		}
	case 5, 6:
		r.rememberPitch(state, cell.Command, cell.Param)
		if state.pitch >= 0xe0 {
			return fmt.Errorf("unsupported fine pitch slide %c%02X", 'A'+cell.Command-1, state.pitch)
		}
	case 7:
		r.rememberPitch(state, cell.Command, cell.Param)
	case 15:
		module.Remember(&state.offset, cell.Param)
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

func (r *Replay[T]) rememberPitch(state *channelState, command, param uint8) {
	if command == 7 && r.module.Flags&32 != 0 {
		module.Remember(&state.porta, param)
	} else {
		module.Remember(&state.pitch, param)
	}
}

func (c Cell) volumeEffect() (command, param uint8) {
	if !c.has(4) {
		return 0, 0
	}
	switch v := c.Volume; {
	case v >= 85 && v <= 94:
		return 4, v - 85
	case v >= 95 && v <= 104:
		return 4, v - 95
	case v >= 105 && v <= 114:
		return 5, (v - 105) * 4
	case v >= 115 && v <= 124:
		return 6, (v - 115) * 4
	case v >= 193 && v <= 202:
		speeds := [10]uint8{0, 1, 4, 8, 16, 32, 64, 96, 128, 255}
		return 7, speeds[v-193]
	default:
		return 0, 0
	}
}

func (r *Replay[T]) slide(ctx *tracker.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	ch := tracker.ChannelID(index)
	volume, period := state.volume, state.period
	column, _ := cell.volumeEffect()
	if column == 4 {
		delta := int(state.columnVolume)
		if cell.Volume >= 95 {
			delta = -delta
		}
		state.volume = max(0, min(64, state.volume+delta))
	} else {
		r.slidePitch(state, column)
	}
	if cell.has(8) {
		if cell.Command == 4 {
			up, down := int(state.volumeSlide>>4), int(state.volumeSlide&15)
			if up == 0 || down == 0 {
				state.volume = max(0, min(64, state.volume+up-down))
			}
		} else {
			r.slidePitch(state, cell.Command)
		}
	}
	if volume != state.volume {
		if err := module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), r.gain(index))); err != nil {
			return err
		}
	}
	if period != state.period {
		return module.SetSourceRate(ctx, ch, r.sourceRate(state.period))
	}
	return nil
}

func (r *Replay[T]) slidePitch(state *channelState, command uint8) {
	if state.period == 0 {
		return
	}
	switch command {
	case 5:
		state.period += float64(state.pitch) * 4
	case 6:
		state.period = max(1, state.period-float64(state.pitch)*4)
	case 7:
		if state.target != 0 {
			param := state.pitch
			if r.module.Flags&32 != 0 {
				param = state.porta
			}
			state.period = module.ApproachPeriod(state.period, state.target, float64(param)*4)
		}
	}
}

const periodClock = 1712 * 8363

func (r *Replay[T]) notePeriod(note uint8, sourceRate int64) float64 {
	semitones := float64(int(note) - 60)
	if r.module.Flags&8 != 0 {
		return max(1, 4608-semitones*64-768*math.Log2(float64(sourceRate)/8363))
	}
	return periodClock / (float64(sourceRate) * math.Exp2(semitones/12))
}

func (r *Replay[T]) sourceRate(period float64) float64 {
	if r.module.Flags&8 != 0 {
		return 8363 * math.Exp2((4608-period)/768)
	}
	return periodClock / period
}

func (r *Replay[T]) gain(index int) float64 {
	state := &r.channels[index]
	return float64(state.volume) * float64(state.sampleVolume) * float64(r.module.ChannelVolume[index]) *
		float64(r.module.GlobalVolume) / (64 * 64 * 64 * 128)
}
