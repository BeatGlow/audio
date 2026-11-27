// Package mod loads four-channel M.K. modules and replays their PCM samples.
package mod

import (
	"encoding/binary"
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
const Profile = "four-channel M.K. MOD (PAL CIA)"

const (
	channels   = 4
	rows       = 64
	slots      = 31
	paulaClock = 3546894.6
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
	m := &Module{Title: module.Name(header[:20]), SongLength: header[950], Restart: header[951]}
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
				cell := Cell{Sample: b[0]&0xf0 | b[2]>>4, Period: uint16(b[0]&0xf)<<8 | uint16(b[1]), Effect: b[2] & 0xf, Param: b[3]}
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
			Name: module.Name(h[:22]), Length: words(h[22:]), FineTune: fineTune, Volume: h[25],
			LoopStart: words(h[26:]), LoopLength: words(h[28:]),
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
	module   *Module
	selected [channels]uint8
	volume   [channels]uint8
}

// NewReplay builds the PCM bank and tracker configuration for a parsed module.
func NewReplay[T audio.Sample](m *Module) (*Replay[T], tracker.ReplayConfig[T], error) {
	var config tracker.ReplayConfig[T]
	if m == nil || m.SongLength == 0 || int(m.SongLength) > len(m.Orders) {
		return nil, config, errors.New("MOD replay requires a parsed song with playable orders")
	}
	config.Channels, config.VoiceLimit = channels, channels
	config.InitialTiming = tracker.TickTiming{SecondsPerTick: tickSeconds(125), TicksPerRow: 6}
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
			loop = &synth.SampleLoop{StartFrame: sample.LoopStart, EndFrame: sample.LoopStart + sample.LoopLength}
		}
		instrument, err := module.Instrument[T](sample.PCM, 8363, loop, nil, nil)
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

// Reset clears channel state before a pass through the song.
func (r *Replay[T]) Reset() error {
	clear(r.selected[:])
	clear(r.volume[:])
	return nil
}

// StepTick applies note triggers and the first slice's row commands.
func (r *Replay[T]) StepTick(ctx *tracker.TickContext) error {
	pos := ctx.Position()
	if pos.Tick != 0 {
		return nil
	}
	pattern := r.module.Orders[pos.Order]
	pan := [channels]float64{-1, 1, 1, -1}
	for index, cell := range r.module.Patterns[pattern][pos.Row] {
		ch := tracker.ChannelID(index)
		if cell.Sample > slots {
			return fmt.Errorf("MOD pattern %d row %d channel %d: invalid sample %d", pattern, pos.Row, index, cell.Sample)
		}
		if cell.Sample != 0 {
			r.selected[index] = cell.Sample
			r.volume[index] = r.module.Samples[cell.Sample-1].Volume
		}
		switch cell.Effect {
		case 0:
			if cell.Param != 0 {
				return fmt.Errorf("MOD pattern %d row %d channel %d: unsupported arpeggio %02X", pattern, pos.Row, index, cell.Param)
			}
		case 0xc:
			r.volume[index] = min(cell.Param, 64)
		case 0xf:
			switch {
			case cell.Param == 0:
				ctx.EndSong()
			case cell.Param < 32:
				if err := ctx.SetSpeed(int(cell.Param)); err != nil {
					return err
				}
			default:
				if err := ctx.SetTickDuration(tickSeconds(cell.Param)); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("MOD pattern %d row %d channel %d: unsupported command %X%02X", pattern, pos.Row, index, cell.Effect, cell.Param)
		}
		gain := float64(r.volume[index]) / 64
		if slot := r.selected[index]; cell.Period != 0 && slot != 0 {
			s := r.module.Samples[slot-1]
			if s.PCM.Samples() == 0 {
				if err := module.Emit(ctx, ch, synth.CutAt(ctx.Frame())); err != nil {
					return err
				}
				continue
			}
			hz := paulaClock / float64(cell.Period) * math.Exp2(float64(s.FineTune)/96)
			if err := module.Trigger(ctx, ch, tracker.InstrumentID(slot), hz, gain, pan[index]); err != nil {
				return err
			}
		} else if cell.Sample != 0 || cell.Effect == 0xc {
			if err := module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), gain)); err != nil {
				return err
			}
		}
	}
	return nil
}
