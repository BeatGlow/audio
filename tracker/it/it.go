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

// Parse validates IT sample-mode orders, packed patterns and uncompressed PCM.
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
		Title: module.Name(h[4:30]), HighlightMinor: h[30], HighlightMajor: h[31],
		CreatedVersion: module.U16(h[40:]), CompatibleVersion: module.U16(h[42:]), Flags: module.U16(h[44:]), Special: module.U16(h[46:]),
		GlobalVolume: h[48], MixVolume: h[49], Speed: h[50], BPM: h[51], Separation: h[52], PitchWheelDepth: h[53],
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
		Name: module.Name(h[20:46]), Filename: module.Name(h[4:16]), GlobalVolume: h[16], Flags: h[17],
		Volume: h[18], Convert: h[46], Pan: h[47], Length: module.U32(h[48:]),
		LoopStart: module.U32(h[52:]), LoopEnd: module.U32(h[56:]), C5Speed: module.U32(h[60:]),
		SustainStart: module.U32(h[64:]), SustainEnd: module.U32(h[68:]), DataOffset: module.U32(h[72:]),
		VibratoSpeed: h[76], VibratoDepth: h[77], VibratoRate: h[78], VibratoType: h[79],
	}
	if s.GlobalVolume > 64 || s.Volume > 64 || s.Pan&128 != 0 && s.Pan&127 > 64 {
		return s, errors.New("invalid PCM volume or pan")
	}
	if s.Flags&1 == 0 || s.Length == 0 {
		return s, nil
	}
	if s.Flags&8 != 0 || s.Convert&^7 != 0 {
		return s, errors.New("sample encoding is outside the uncompressed IT PCM profile")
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
	s.PCM, err = module.PCM(data, s.DataOffset, s.Length, planes, width, s.Convert&1 != 0, s.Convert&4 != 0, s.Convert&2 != 0)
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
				{[]*uint8{&cell.Note}, []*uint8{&memory.Note}},
				{[]*uint8{&cell.Instrument}, []*uint8{&memory.Instrument}},
				{[]*uint8{&cell.Volume}, []*uint8{&memory.Volume}},
				{[]*uint8{&cell.Command, &cell.Param}, []*uint8{&memory.Command, &memory.Param}},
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
	selected uint8
	volume   uint8
	pan      float64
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
	config.InitialTiming = tracker.TickTiming{SecondsPerTick: 2.5 / float64(m.BPM), TicksPerRow: int(m.Speed)}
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
		var envelope synth.Envelope
		if sustain != nil {
			// Let a released voice leave its sustain loop and play the remaining PCM.
			envelope = synth.PointEnvelope{Points: []synth.EnvelopePoint{{Value: 1}}}
		}
		voice, err := module.Instrument[T](sample.PCM, int(sample.C5Speed), loop, sustain, envelope)
		if err != nil {
			return nil, config, fmt.Errorf("IT sample %d: %w", i+1, err)
		}
		config.Instruments[tracker.InstrumentID(i+1)] = voice
	}
	return &Replay[T]{module: m, orders: orders}, config, nil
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

// StepTick applies IT sample-mode notes, direct volume, pan and timing.
func (r *Replay[T]) StepTick(ctx *tracker.TickContext) error {
	pos := ctx.Position()
	if pos.Tick != 0 {
		return nil
	}
	pattern := r.module.Orders[r.orders[pos.Order]]
	for ch, cell := range r.module.Patterns[pattern][pos.Row] {
		if cell.Mask == 0 || r.module.ChannelPan[ch]&128 != 0 {
			continue
		}
		if err := r.playCell(ctx, ch, cell); err != nil {
			return fmt.Errorf("IT pattern %d row %d channel %d: %w", pattern, pos.Row, ch, err)
		}
	}
	return nil
}

func (r *Replay[T]) playCell(ctx *tracker.TickContext, index int, cell Cell) error {
	ch := tracker.ChannelID(index)
	state := &r.channels[index]
	instrumentChange := cell.has(2) && cell.Instrument != 0
	if instrumentChange {
		state.selected = cell.Instrument
	}
	var sample *Sample
	if state.selected != 0 && int(state.selected) <= len(r.module.Samples) {
		sample = &r.module.Samples[state.selected-1]
	}
	noteOn := cell.has(1) && cell.Note < 120
	gainChange, panChange := instrumentChange, false
	if sample != nil && (instrumentChange || noteOn) {
		state.volume = sample.Volume
		if sample.Pan&128 != 0 {
			state.pan = float64(sample.Pan&127)/32 - 1
			panChange = true
		}
	}
	if cell.has(4) {
		switch {
		case cell.Volume <= 64:
			state.volume, gainChange = cell.Volume, true
		case cell.Volume >= 128 && cell.Volume <= 192:
			state.pan, panChange = float64(int(cell.Volume)-160)/32, true
		default:
			return fmt.Errorf("unsupported volume-column command %02X", cell.Volume)
		}
	}
	if cell.has(8) {
		switch cell.Command {
		case 0:
		case 1:
			if cell.Param != 0 {
				if err := ctx.SetSpeed(int(cell.Param)); err != nil {
					return err
				}
			}
		case 20:
			if cell.Param < 32 {
				return fmt.Errorf("unsupported tempo command T%02X", cell.Param)
			}
			if err := ctx.SetTickDuration(2.5 / float64(cell.Param)); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported command %02X %02X", cell.Command, cell.Param)
		}
	}
	if cell.has(1) {
		switch cell.Note {
		case 254:
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		case 255:
			return module.Emit(ctx, ch, synth.ReleaseAt(ctx.Frame()))
		default:
			if !noteOn {
				return fmt.Errorf("unsupported special note %02X", cell.Note)
			}
		}
	}
	pan := state.pan * float64(r.module.Separation) / 128
	if panChange && !noteOn {
		if err := module.Emit(ctx, ch, synth.SetPanAt(ctx.Frame(), pan)); err != nil {
			return err
		}
	}
	if sample == nil || sample.PCM.Samples() == 0 {
		return nil
	}
	gain := float64(state.volume) * float64(sample.GlobalVolume) * float64(r.module.ChannelVolume[index]) * float64(r.module.GlobalVolume) / (64 * 64 * 64 * 128)
	if noteOn {
		hz := float64(sample.C5Speed) * math.Exp2(float64(int(cell.Note)-60)/12)
		return module.Trigger(ctx, ch, tracker.InstrumentID(state.selected), hz, gain, pan)
	}
	if gainChange {
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), gain))
	}
	return nil
}
