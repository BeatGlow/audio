package sequencer

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
)

// PatternID identifies a pattern in an authored song. IDs start at one.
type PatternID uint32

// Timing describes the authored beat, row, and tick subdivisions.
type Timing struct {
	BPM         float64
	RowsPerBeat int
	TicksPerRow int
}

func (t Timing) tickTiming() (TickTiming, error) {
	if !(t.BPM > 0) || math.IsInf(t.BPM, 0) || t.RowsPerBeat <= 0 || t.TicksPerRow <= 0 {
		return TickTiming{}, errors.New("sequencer: timing requires finite positive BPM, rows per beat, and ticks per row")
	}
	seconds := 60 / t.BPM / float64(t.RowsPerBeat) / float64(t.TicksPerRow)
	if !(seconds > 0) || math.IsInf(seconds, 0) {
		return TickTiming{}, errors.New("sequencer: authored tick duration is not representable")
	}
	return TickTiming{
		SecondsPerTick: seconds,
		TicksPerRow:    t.TicksPerRow,
	}, nil
}

// NoteAction determines what a cell does to its channel's foreground note.
type NoteAction uint8

const (
	NoteUnchanged NoteAction = iota // Keep the current note.
	NoteTrigger                     // Start a new note.
	NoteRelease                     // Release the current note.
	NoteCut                         // Stop the current note immediately.
)

// EffectSpec creates an effect for a single authored cell slot. Specs are
// immutable and NewEffect must be safe to call concurrently. Return fresh
// state per call or a shared immutable effect safe for concurrent use.
type EffectSpec interface {
	NewEffect() (Effect, error)
}

// Cell holds one channel's settings and note action on a pattern row. An
// empty cell holds the current state.
type Cell struct {
	Action     NoteAction
	Key        uint8        // MIDI key for NoteTrigger.
	Instrument InstrumentID // Zero keeps the current instrument.
	Gain       *float64     // Nil keeps the current channel gain.
	Effects    []EffectSpec
}

type pattern struct {
	rows   int
	cells  []Cell
	timing map[int]Timing
}

// Song is an editable pattern grid and order list. Serialize its edits with
// other operations on the song. Existing players own independent snapshots.
type Song[T audio.Sample] struct {
	channels    int
	timing      Timing
	instruments []synth.Instrument[T]
	patterns    []pattern
	order       []PatternID
}

// NewSong creates an empty authored song.
func NewSong[T audio.Sample](channels int, timing Timing) (*Song[T], error) {
	if channels <= 0 || uint64(channels) > math.MaxUint32 {
		return nil, errors.New("sequencer: invalid authored channel count")
	}
	if _, err := timing.tickTiming(); err != nil {
		return nil, err
	}
	return &Song[T]{
		channels: channels,
		timing:   timing,
	}, nil
}

// AddInstrument adds a reusable instrument and returns its nonzero ID.
func (s *Song[T]) AddInstrument(instrument synth.Instrument[T]) (InstrumentID, error) {
	if instrument == nil {
		return 0, errors.New("sequencer: cannot add a nil instrument")
	}
	if uint64(len(s.instruments)) >= math.MaxUint32 {
		return 0, errors.New("sequencer: authored instrument ID space exhausted")
	}
	s.instruments = append(s.instruments, instrument)
	return InstrumentID(len(s.instruments)), nil
}

// AddPattern creates a blank pattern with the song's channel count.
func (s *Song[T]) AddPattern(rows int) (PatternID, error) {
	if s.channels <= 0 || rows <= 0 || rows > math.MaxInt/s.channels {
		return 0, errors.New("sequencer: invalid authored pattern dimensions")
	}
	if uint64(len(s.patterns)) >= math.MaxUint32 {
		return 0, errors.New("sequencer: authored pattern ID space exhausted")
	}
	s.patterns = append(s.patterns, pattern{
		rows:  rows,
		cells: make([]Cell, rows*s.channels),
	})
	return PatternID(len(s.patterns)), nil
}

// SetOrder replaces the playback order with a copy of the supplied list.
func (s *Song[T]) SetOrder(order []PatternID) error {
	for i, id := range order {
		if _, err := s.pattern(id); err != nil {
			return fmt.Errorf("order %d: %w", i, err)
		}
	}
	s.order = slices.Clone(order)
	return nil
}

func (s *Song[T]) pattern(id PatternID) (*pattern, error) {
	if id == 0 || uint64(id) > uint64(len(s.patterns)) {
		return nil, fmt.Errorf("sequencer: unknown authored pattern %d", id)
	}
	return &s.patterns[int(id)-1], nil
}

func (s *Song[T]) cell(id PatternID, row, channel int) (*Cell, error) {
	p, err := s.pattern(id)
	if err != nil {
		return nil, err
	}
	if row < 0 || row >= p.rows || channel < 0 || channel >= s.channels {
		return nil, fmt.Errorf("sequencer: pattern %d cell (%d, %d) is out of range", id, row, channel)
	}
	return &p.cells[row*s.channels+channel], nil
}

func cloneCell(cell Cell) Cell {
	if cell.Gain != nil {
		gain := *cell.Gain
		cell.Gain = &gain
	}
	cell.Effects = slices.Clone(cell.Effects)
	return cell
}

// Cell returns a copy of the selected cell. Editing the returned value is
// independent of the song until a call to SetCell.
func (s *Song[T]) Cell(id PatternID, row, channel int) (Cell, error) {
	cell, err := s.cell(id, row, channel)
	if err != nil {
		return Cell{}, err
	}
	return cloneCell(*cell), nil
}

// SetCell validates and copies the supplied cell into a pattern.
func (s *Song[T]) SetCell(id PatternID, row, channel int, cell Cell) error {
	dest, err := s.cell(id, row, channel)
	if err != nil {
		return err
	}
	if err := validateCell(cell, len(s.instruments)); err != nil {
		return fmt.Errorf("pattern %d row %d channel %d: %w", id, row, channel, err)
	}
	*dest = cloneCell(cell)
	return nil
}

func validateCell(cell Cell, instruments int) error {
	if cell.Action > NoteCut {
		return errors.New("sequencer: unknown authored note action")
	}
	if cell.Action == NoteTrigger && cell.Key > 127 {
		return errors.New("sequencer: authored note key is outside the MIDI range")
	}
	if uint64(cell.Instrument) > uint64(instruments) {
		return fmt.Errorf("sequencer: unknown authored instrument %d", cell.Instrument)
	}
	if cell.Gain != nil && !validGain(*cell.Gain) {
		return errors.New("sequencer: authored gain must be in [0, 1]")
	}
	for i, spec := range cell.Effects {
		if spec == nil {
			return fmt.Errorf("sequencer: authored effect %d is nil", i)
		}
	}
	return nil
}

// SetRowTiming changes the timing at the start of a pattern row. The new
// timing carries forward through later rows and orders until another change.
func (s *Song[T]) SetRowTiming(id PatternID, row int, timing Timing) error {
	p, err := s.pattern(id)
	if err != nil {
		return err
	}
	if row < 0 || row >= p.rows {
		return fmt.Errorf("sequencer: pattern %d row %d is out of range", id, row)
	}
	if _, err := timing.tickTiming(); err != nil {
		return err
	}
	if p.timing == nil {
		p.timing = make(map[int]Timing)
	}
	p.timing[row] = timing
	return nil
}

// PreviewInstrument opens an independent voice in the host's PCM format.
// Schedule a trigger and release or cut on the returned voice to play it.
func (s *Song[T]) PreviewInstrument(id InstrumentID, format audio.Format) (synth.Voice[T], error) {
	if id == 0 || uint64(id) > uint64(len(s.instruments)) {
		return nil, fmt.Errorf("sequencer: unknown authored instrument %d", id)
	}
	if err := audio.ValidateFormat[T](format); err != nil {
		return nil, err
	}
	voice, err := s.instruments[int(id)-1].NewVoice(format.Clone())
	if err != nil {
		return nil, err
	}
	if voice == nil || !format.Equal(voice.PCMFormat()) {
		return nil, fmt.Errorf("%w: preview voice must match the requested format", audio.ErrFormat)
	}
	return voice, nil
}
