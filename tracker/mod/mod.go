// Package mod loads four-channel M.K. modules and replays their PCM samples.
package mod

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/internal/module"
)

// Profile is the name of the supported playback profile.
const Profile = "four-channel M.K. MOD (PAL CIA)"

const (
	channels   = 4
	rows       = 64
	slots      = 31
	paulaClock = 3546895.0
	ciaClock   = paulaClock / 5
)

// Cell preserves the native sample number, period, and effect bytes.
type Cell struct {
	Sample uint8
	Period uint16
	Effect uint8
	Param  uint8
}

// Pattern stores rows in native channel order.
type Pattern [rows][channels]Cell

// Sample describes a signed 8-bit PCM slot. Lengths and loop positions are
// measured in source frames, and FineTune uses eighths of a semitone.
type Sample struct {
	Name       string
	Length     int64
	FineTune   int8
	Volume     uint8
	LoopStart  int64
	LoopLength int64
	PCM        audio.Buffer[float64]
}

// Module contains the song header, patterns and one-based sample slots.
type Module struct {
	Title      string
	SongLength uint8
	Restart    uint8
	Orders     [128]uint8
	Patterns   []Pattern
	Samples    [slots]Sample
}

// Load reads a module of at most 256 MiB.
func Load(r io.Reader) (*Module, error) {
	data, err := module.Read(r)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse validates and decodes an M.K. module.
func Parse(data []byte) (*Module, error) {
	if len(data) > module.MaxFileSize {
		return nil, errors.New("MOD file exceeds 256 MiB")
	}
	header, err := module.Span(data, 0, 1084)
	if err != nil {
		return nil, err
	}
	if string(header[1080:]) != "M.K." {
		return nil, errors.New("MOD requires the four-channel M.K. signature")
	}
	m := &Module{
		Title:      module.Name(header[:20]),
		SongLength: header[950],
		Restart:    header[951],
	}
	copy(m.Orders[:], header[952:1080])
	if m.SongLength == 0 || m.SongLength > uint8(len(m.Orders)) {
		return nil, fmt.Errorf("MOD has invalid order count %d", m.SongLength)
	}
	var patternCount int
	for _, pattern := range m.Orders[:m.SongLength] {
		if pattern >= 128 {
			return nil, fmt.Errorf("MOD has invalid pattern index %d", pattern)
		}
		patternCount = max(patternCount, int(pattern)+1)
	}
	patternBytes, err := module.Span(data, 1084, int64(patternCount*rows*channels*4))
	if err != nil {
		return nil, err
	}
	m.Patterns = make([]Pattern, patternCount)
	for p := range m.Patterns {
		for row := range m.Patterns[p] {
			for ch := range m.Patterns[p][row] {
				b := patternBytes[:4]
				patternBytes = patternBytes[4:]
				cell := Cell{
					Sample: b[0]&0xf0 | b[2]>>4,
					Period: uint16(b[0]&0xf)<<8 | uint16(b[1]),
					Effect: b[2] & 0xf,
					Param:  b[3],
				}
				if cell.Sample > slots {
					return nil, fmt.Errorf("MOD pattern %d row %d channel %d has invalid sample %d", p, row, ch, cell.Sample)
				}
				m.Patterns[p][row][ch] = cell
			}
		}
	}
	offset := int64(1084 + patternCount*rows*channels*4)
	for i := range m.Samples {
		h := header[20+i*30:][:30]
		fineTune := int8(h[24] & 15)
		if fineTune >= 8 {
			fineTune -= 16
		}
		s := Sample{
			Name:       module.Name(h[:22]),
			Length:     words(h[22:]),
			FineTune:   fineTune,
			Volume:     h[25],
			LoopStart:  words(h[26:]),
			LoopLength: words(h[28:]),
		}
		if s.Volume > 64 {
			return nil, fmt.Errorf("MOD sample %d has invalid volume %d", i+1, s.Volume)
		}
		if s.LoopLength > 2 && s.LoopStart+s.LoopLength > s.Length {
			return nil, fmt.Errorf("MOD sample %d loop exceeds its sample data", i+1)
		}
		if s.Length != 0 {
			s.PCM, err = module.PCM(data, offset, s.Length, 1, 1, true, false, false)
			if err != nil {
				return nil, fmt.Errorf("MOD sample %d: %w", i+1, err)
			}
		}
		m.Samples[i] = s
		offset += s.Length
	}
	return m, nil
}

func words(data []byte) int64 { return 2 * int64(binary.BigEndian.Uint16(data)) }

// Replay implements the M.K. PAL CIA PCM profile.
type Replay[T audio.Sample] struct {
	module       *Module
	channels     [channels]channelState
	pendingTempo uint8
	speed, tempo uint8
}

// NewReplay builds the PCM bank and tracker configuration for a parsed module.
func NewReplay[T audio.Sample](m *Module) (*Replay[T], tracker.ReplayConfig[T], error) {
	var config tracker.ReplayConfig[T]
	if m == nil || m.SongLength == 0 || int(m.SongLength) > len(m.Orders) {
		return nil, config, errors.New("MOD replay requires a parsed song with playable orders")
	}
	config.Channels, config.VoiceLimit = channels, channels
	config.InitialTiming = tracker.TickTiming{
		SecondsPerTick: tickSeconds(125),
		TicksPerRow:    6,
	}
	for _, order := range m.Orders[:m.SongLength] {
		if int(order) >= len(m.Patterns) {
			return nil, config, fmt.Errorf("MOD order points to missing pattern %d", order)
		}
		config.OrderRows = append(config.OrderRows, rows)
	}
	config.Instruments = make(map[tracker.InstrumentID]synth.Instrument[T])
	for i, sample := range m.Samples {
		if sample.PCM.Samples() == 0 {
			continue
		}
		var loop *synth.SampleLoop
		if sample.LoopLength > 2 {
			loop = &synth.SampleLoop{
				StartFrame: sample.LoopStart,
				EndFrame:   sample.LoopStart + sample.LoopLength,
			}
		}
		samples := sample.PCM
		if len(samples) != 1 {
			return nil, config, fmt.Errorf("MOD sample %d must be mono", i+1)
		}
		if sample.LoopStart+sample.LoopLength <= 2 && samples.Samples() >= 2 {
			// ProTracker silences the first word so the eventual DMA
			// fallback loop does not buzz. Keep parsed source PCM intact.
			plane := slices.Clone(samples[0])
			clear(plane[:2])
			samples = audio.Buffer[float64]{plane}
		}
		instrument, err := module.Instrument[T](samples, 8363, loop, nil, nil)
		if err != nil {
			return nil, config, fmt.Errorf("MOD sample %d: %w", i+1, err)
		}
		config.Instruments[tracker.InstrumentID(i+1)] = instrument
	}
	return &Replay[T]{module: m}, config, nil
}

func tickSeconds(bpm uint8) float64 {
	return (math.Floor(1773447/float64(bpm)) + 1) / ciaClock
}

// Reset clears channel and timing state before a pass through the song.
func (r *Replay[T]) Reset() error {
	clear(r.channels[:])
	r.pendingTempo = 0
	r.speed, r.tempo = 6, 125
	return nil
}

type channelState struct {
	sample                     uint8
	volume                     int
	period, target, portaSpeed int
	offsetMemory               uint8
	start, end                 int64
}

// StepTick applies ProTracker 2 row commands and later-tick slides.
func (r *Replay[T]) StepTick(ctx *tracker.TickContext) error {
	if bpm := r.pendingTempo; bpm != 0 {
		r.pendingTempo = 0
		if err := ctx.SetTickDuration(tickSeconds(bpm)); err != nil {
			return err
		}
		r.tempo = bpm
	}
	pos := ctx.Position()
	pattern := r.module.Orders[pos.Order]
	for index, cell := range r.module.Patterns[pattern][pos.Row] {
		var err error
		if pos.Tick == 0 {
			err = r.playRow(ctx, index, cell)
		} else {
			err = r.slide(ctx, index, cell)
		}
		if err != nil {
			return fmt.Errorf("MOD pattern %d row %d channel %d: %w", pattern, pos.Row, index, err)
		}
	}
	return nil
}

func (r *Replay[T]) playRow(ctx *tracker.TickContext, index int, cell Cell) error {
	ch := tracker.ChannelID(index)
	state := &r.channels[index]
	if cell.Sample > slots {
		return fmt.Errorf("invalid sample %d", cell.Sample)
	}
	if cell.Sample != 0 {
		s := r.module.Samples[cell.Sample-1]
		state.sample, state.volume, state.start, state.end = cell.Sample, int(s.Volume), 0, s.Length
		if s.LoopStart != 0 && s.LoopLength > 2 {
			state.end = s.LoopStart + s.LoopLength
		}
	}
	switch cell.Effect {
	case 0:
		if cell.Param != 0 {
			return fmt.Errorf("unsupported arpeggio %02X", cell.Param)
		}
	case 1, 2, 3, 0xa:
	case 9:
		if cell.Param != 0 {
			state.offsetMemory = cell.Param
		}
		state.applyOffset()
	case 0xb:
		if int(cell.Param) >= int(r.module.SongLength) {
			ctx.EndSong()
		} else {
			if err := ctx.JumpOrder(int(cell.Param)); err != nil {
				return err
			}
			if err := ctx.BreakPattern(0); err != nil {
				return err
			}
		}
	case 0xc:
		state.volume = min(int(cell.Param), 64)
	case 0xd:
		row := module.DecimalRow(cell.Param)
		if row >= rows {
			row = 0
		}
		if err := ctx.BreakPattern(row); err != nil {
			return err
		}
	case 0xf:
		switch {
		case cell.Param == 0:
			ctx.EndSong()
		case cell.Param < 32:
			if err := ctx.SetSpeed(int(cell.Param)); err != nil {
				return err
			}
			r.speed = cell.Param
		default:
			// The CIA has already reloaded the old interval for this tick.
			r.pendingTempo = cell.Param
		}
	default:
		return fmt.Errorf("unsupported command %X%02X", cell.Effect, cell.Param)
	}

	if cell.Period != 0 {
		var fineTune int8
		if state.sample != 0 {
			fineTune = r.module.Samples[state.sample-1].FineTune
		}
		if cell.Effect == 3 {
			state.target = portamentoTarget(int(cell.Period), fineTune)
		} else if state.sample != 0 {
			sample := r.module.Samples[state.sample-1]
			state.period = tunedPeriod(int(cell.Period), fineTune)
			if state.period == 0 || sample.PCM.Samples() == 0 || state.start >= state.end {
				return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
			}
			return state.trigger(ctx, ch, sample, cell.Effect == 9)
		}
	}
	if cell.Sample != 0 || cell.Effect == 0xc {
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), float64(state.volume)/64))
	}
	return nil
}

func (s *channelState) applyOffset() {
	offset := 256 * int64(s.offsetMemory)
	if offset < s.end-s.start {
		s.start += offset
	} else {
		s.end = min(s.end, s.start+2)
	}
}

func (s *channelState) trigger(ctx *tracker.TickContext, ch tracker.ChannelID, sample Sample, offsetCommand bool) error {
	start, end := s.start, s.end
	if offsetCommand {
		// The second 9xx updates the pointer for later notes. Paula has
		// already latched the original start and length for this trigger.
		s.applyOffset()
	}
	voice, err := ctx.StartVoice(ch, tracker.InstrumentID(s.sample), synth.Trigger{
		Pitch: synth.Pitch{
			Kind:  synth.PitchSampleStep,
			Value: paulaClock / (float64(s.period) * float64(ctx.RateHz())),
		},
		Gain:              float64(s.volume) / 64,
		OffsetSourceFrame: start,
	}, tracker.CutPrior)
	if err != nil {
		return err
	}
	normalEnd := sample.Length
	if sample.LoopLength > 2 {
		normalEnd = sample.LoopStart + sample.LoopLength
	}
	if end != normalEnd {
		window := synth.PCMFirstPass{EndSourceFrame: end}
		if err := ctx.Emit(voice, synth.VoiceEvent{
			Frame:   ctx.Frame(),
			Control: window,
		}); err != nil {
			return err
		}
	}
	pan := [channels]float64{-1, 1, 1, -1}
	return ctx.Emit(voice, synth.SetPanAt(ctx.Frame(), pan[ch]))
}

func (r *Replay[T]) slide(ctx *tracker.TickContext, index int, cell Cell) error {
	ch := tracker.ChannelID(index)
	state := &r.channels[index]
	param := int(cell.Param)
	switch cell.Effect {
	case 1, 2:
		if state.period == 0 || param == 0 {
			return nil
		}
		if cell.Effect == 1 {
			state.period = max((state.period-param)&0xfff, 113)
		} else {
			state.period = min((state.period+param)&0xfff, 856)
		}
	case 3:
		if param != 0 {
			state.portaSpeed = param
		}
		if state.target == 0 || state.period == 0 || state.portaSpeed == 0 {
			return nil
		}
		state.period = module.Approach(state.period, state.target, state.portaSpeed)
		if state.period == state.target {
			state.target = 0
		}
	case 0xa:
		state.volume = module.SlideVolume(state.volume, cell.Param)
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), float64(state.volume)/64))
	default:
		return nil
	}
	return module.SetSourceRate(ctx, ch, paulaClock/float64(state.period))
}
