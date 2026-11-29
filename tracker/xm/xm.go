// Package xm loads FastTracker 2 XM 1.04 modules and replays pitched PCM.
package xm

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
const Profile = "FastTracker 2 XM 1.04 PCM"

const sampleRate = 8363

// Cell retains the XM note, instrument, volume-column and command bytes.
type Cell struct {
	Note, Instrument, Volume, Effect, Param uint8
}

// Pattern stores rows in native channel order.
type Pattern [][]Cell

// Sample describes a delta-encoded mono slot. Length and loop fields are
// measured in bytes, as in the XM header. PCM holds decoded source frames.
type Sample struct {
	Name                          string
	Length, LoopStart, LoopLength int64
	Volume, Type, Pan, Reserved   uint8
	FineTune, RelativeNote        int8
	PCM                           audio.Buffer[float64]
}

// EnvelopePoint is a native tick and level.
type EnvelopePoint struct {
	Tick, Value int
}

// Envelope preserves an instrument's native point list and loop indices.
type Envelope struct {
	Points                             []EnvelopePoint
	Sustain, LoopStart, LoopEnd, Flags uint8
}

// Instrument contains the note-to-sample map and native playback metadata.
type Instrument struct {
	Name                                                 string
	Type                                                 uint8
	Keymap                                               [96]uint8
	Volume, Pan                                          Envelope
	VibratoType, VibratoSweep, VibratoDepth, VibratoRate uint8
	Fadeout                                              int
	Samples                                              []Sample
}

// Module contains an XM 1.04 song and its native timing and pitch flags.
type Module struct {
	Title, Tracker                                string
	Version, Restart, Channels, Flags, Speed, BPM int
	Orders                                        []uint8
	Patterns                                      []Pattern
	Instruments                                   []Instrument
}

// Load reads a module of at most 256 MiB.
func Load(r io.Reader) (*Module, error) {
	data, err := module.Read(r)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse validates XM 1.04 patterns, instruments and mono PCM.
func Parse(data []byte) (*Module, error) {
	if len(data) > module.MaxFileSize {
		return nil, errors.New("XM file exceeds 256 MiB")
	}
	h, err := module.Span(data, 0, 80)
	if err != nil {
		return nil, err
	}
	if string(h[:17]) != "Extended Module: " || h[37] != 0x1a || module.U16(h[58:]) != 0x104 {
		return nil, errors.New("XM requires a FastTracker 2 XM 1.04 header")
	}
	headerSize := module.U32(h[60:])
	orderCount, storedPatterns, instrumentCount := module.U16(h[64:]), module.U16(h[70:]), module.U16(h[72:])
	m := &Module{
		Title:    module.Name(h[17:37]),
		Tracker:  module.Name(h[38:58]),
		Version:  module.U16(h[58:]),
		Restart:  module.U16(h[66:]),
		Channels: module.U16(h[68:]),
		Flags:    module.U16(h[74:]),
		Speed:    module.U16(h[76:]),
		BPM:      module.U16(h[78:]),
	}
	if orderCount < 1 || orderCount > 256 || storedPatterns > 256 || instrumentCount > 128 ||
		m.Channels < 1 || m.Channels > 32 || m.Speed < 1 || m.Speed > 31 || m.BPM < 32 || m.BPM > 255 ||
		headerSize < 20+int64(orderCount) {
		return nil, errors.New("XM header has invalid counts, size or timing")
	}
	songHeader, err := module.Span(data, 60, headerSize)
	if err != nil {
		return nil, err
	}
	m.Orders = append([]uint8(nil), songHeader[20:20+orderCount]...)
	patternCount := storedPatterns
	for _, order := range m.Orders {
		// FastTracker permits orders referring to unwritten, empty patterns.
		patternCount = max(patternCount, int(order)+1)
	}
	m.Patterns = make([]Pattern, patternCount)
	offset := int64(60) + headerSize
	for i := 0; i < storedPatterns; i++ {
		pattern, next, err := readPattern(data, offset, m.Channels)
		if err != nil {
			return nil, fmt.Errorf("XM pattern %d: %w", i, err)
		}
		m.Patterns[i], offset = pattern, next
	}
	for i := storedPatterns; i < patternCount; i++ {
		m.Patterns[i] = makePattern(64, m.Channels)
	}
	m.Instruments = make([]Instrument, instrumentCount)
	budget := module.MaxPCMValues
	for i := range m.Instruments {
		instrument, next, err := readInstrument(data, offset, &budget)
		if err != nil {
			return nil, fmt.Errorf("XM instrument %d: %w", i+1, err)
		}
		m.Instruments[i], offset = instrument, next
	}
	return m, nil
}

func makePattern(rows, channels int) Pattern {
	pattern := make(Pattern, rows)
	cells := make([]Cell, rows*channels)
	for row := range pattern {
		pattern[row] = cells[row*channels : (row+1)*channels : (row+1)*channels]
	}
	return pattern
}

func readPattern(data []byte, offset int64, channels int) (Pattern, int64, error) {
	header, err := module.Span(data, offset, 9)
	if err != nil {
		return nil, 0, err
	}
	size, rows, packed := module.U32(header), module.U16(header[5:]), module.U16(header[7:])
	if size < 9 || header[4] != 0 || rows < 1 || rows > 256 {
		return nil, 0, errors.New("invalid pattern header")
	}
	payload, err := module.Span(data, offset+size, int64(packed))
	if err != nil {
		return nil, 0, err
	}
	pattern := makePattern(rows, channels)
	next := offset + size + int64(packed)
	if packed == 0 {
		return pattern, next, nil
	}
	for row := range pattern {
		for ch := range pattern[row] {
			if len(payload) == 0 {
				return nil, 0, fmt.Errorf("row %d channel %d is missing", row, ch)
			}
			mask := uint8(31)
			if payload[0]&0x80 != 0 {
				mask = payload[0] & 0x7f
				payload = payload[1:]
				if mask&0x60 != 0 {
					return nil, 0, fmt.Errorf("row %d channel %d has invalid packing bits", row, ch)
				}
			}
			cell := &pattern[row][ch]
			for i, field := range []*uint8{&cell.Note, &cell.Instrument, &cell.Volume, &cell.Effect, &cell.Param} {
				if mask&(1<<i) == 0 {
					continue
				}
				if len(payload) == 0 {
					return nil, 0, fmt.Errorf("row %d channel %d is truncated", row, ch)
				}
				*field, payload = payload[0], payload[1:]
			}
			if cell.Note > 97 {
				return nil, 0, fmt.Errorf("row %d channel %d has invalid note %d", row, ch, cell.Note)
			}
		}
	}
	if len(payload) != 0 {
		return nil, 0, errors.New("unexpected bytes after the last pattern row")
	}
	return pattern, next, nil
}

func readInstrument(data []byte, offset int64, budget *int64) (Instrument, int64, error) {
	var inst Instrument
	prefix, err := module.Span(data, offset, 29)
	if err != nil {
		return inst, 0, err
	}
	size, count := module.U32(prefix), module.U16(prefix[27:])
	if size < 29 || count > 32 {
		return inst, 0, errors.New("invalid instrument header size or sample count")
	}
	h, err := module.Span(data, offset, size)
	if err != nil {
		return inst, 0, err
	}
	inst.Name, inst.Type = module.Name(h[4:26]), h[26]
	if count == 0 {
		return inst, offset + size, nil
	}
	if size < 241 {
		return inst, 0, errors.New("truncated instrument envelope header")
	}
	sampleSize := module.U32(h[29:])
	if sampleSize < 40 {
		return inst, 0, errors.New("sample header is shorter than 40 bytes")
	}
	copy(inst.Keymap[:], h[33:129])
	for key, slot := range inst.Keymap {
		if int(slot) >= count {
			return inst, 0, fmt.Errorf("key %d refers to missing sample %d", key+1, slot)
		}
	}
	inst.Volume, err = readEnvelope(h[129:177], h[225], h[227:230], h[233])
	if err != nil {
		return inst, 0, fmt.Errorf("volume envelope: %w", err)
	}
	inst.Pan, err = readEnvelope(h[177:225], h[226], h[230:233], h[234])
	if err != nil {
		return inst, 0, fmt.Errorf("pan envelope: %w", err)
	}
	inst.VibratoType, inst.VibratoSweep, inst.VibratoDepth, inst.VibratoRate = h[235], h[236], h[237], h[238]
	inst.Fadeout = module.U16(h[239:])
	headers, err := module.Span(data, offset+size, int64(count)*sampleSize)
	if err != nil {
		return inst, 0, err
	}
	pcmOffset := offset + size + int64(count)*sampleSize
	inst.Samples = make([]Sample, count)
	for i := range inst.Samples {
		sample, err := readSample(headers[int64(i)*sampleSize:][:40], data, pcmOffset, budget)
		if err != nil {
			return inst, 0, fmt.Errorf("sample %d: %w", i, err)
		}
		inst.Samples[i] = sample
		pcmOffset += sample.Length
	}
	return inst, pcmOffset, nil
}

func readEnvelope(data []byte, count uint8, indices []byte, flags uint8) (Envelope, error) {
	e := Envelope{
		Sustain:   indices[0],
		LoopStart: indices[1],
		LoopEnd:   indices[2],
		Flags:     flags,
	}
	if count > 12 {
		return e, errors.New("too many envelope points")
	}
	for i := range int(count) {
		e.Points = append(e.Points, EnvelopePoint{
			Tick:  module.U16(data[4*i:]),
			Value: module.U16(data[4*i+2:]),
		})
	}
	return e, validateEnvelope(e)
}

func validateEnvelope(e Envelope) error {
	if e.Flags&1 == 0 {
		return nil
	}
	count := len(e.Points)
	if count == 0 || count > 12 || e.Flags&2 != 0 && int(e.Sustain) >= count ||
		e.Flags&4 != 0 && (int(e.LoopEnd) >= count || e.LoopStart > e.LoopEnd) {
		return errors.New("invalid envelope loop or sustain index")
	}
	for i, point := range e.Points {
		if point.Value < 0 || point.Value > 64 || (i == 0 && point.Tick != 0) || (i > 0 && point.Tick <= e.Points[i-1].Tick) {
			return fmt.Errorf("invalid envelope point %d", i)
		}
	}
	return nil
}

func readSample(h, data []byte, offset int64, budget *int64) (Sample, error) {
	s := Sample{
		Name:         module.Name(h[18:]),
		Length:       module.U32(h),
		LoopStart:    module.U32(h[4:]),
		LoopLength:   module.U32(h[8:]),
		Volume:       h[12],
		FineTune:     int8(h[13]),
		Type:         h[14],
		Pan:          h[15],
		RelativeNote: int8(h[16]),
		Reserved:     h[17],
	}
	if s.Volume > 64 || s.Type&^0x13 != 0 || s.Type&3 == 3 || s.Reserved == 0xad {
		return s, errors.New("invalid or unsupported XM sample encoding")
	}
	width := int64(1)
	if s.Type&0x10 != 0 {
		width = 2
	}
	if s.Length%width != 0 || s.Type&3 != 0 &&
		(s.LoopStart%width != 0 || s.LoopLength%width != 0 || s.LoopLength == 0 || s.LoopStart+s.LoopLength > s.Length) {
		return s, errors.New("invalid sample length or loop")
	}
	if s.Length == 0 {
		return s, nil
	}
	if err := module.ReservePCM(budget, s.Length/width); err != nil {
		return s, err
	}
	var err error
	s.PCM, err = module.PCM(data, offset, s.Length/width, 1, int(width), true, true, false)
	return s, err
}

func clipLoop(s Sample) *synth.SampleLoop {
	if s.Type&3 == 0 {
		return nil
	}
	width := int64(1)
	if s.Type&0x10 != 0 {
		width = 2
	}
	loop := &synth.SampleLoop{
		StartFrame: s.LoopStart / width,
		EndFrame:   (s.LoopStart + s.LoopLength) / width,
	}
	if s.Type&3 == 2 {
		loop.Mode = synth.LoopPingPongExclusiveEnd
	}
	return loop
}

type channelState struct {
	instrument, note, sample                             uint8
	gain                                                 int64
	volume, playbackVolume                               int
	pan, samplePan, sampleVolume                         int
	finePitchUp, finePitchDown                           uint8
	extraPitchUp, extraPitchDown                         uint8
	loopStart, loopRemaining                             int
	portaDirection, tremorMemory                         uint8
	glissando, tremorOn                                  bool
	tremorRemaining                                      int
	autoPhase                                            uint8
	autoAmplitude, autoSweep                             int
	playingInstrument                                    *Instrument
	panEnvelope, volumeEnv                               nativeEnvelope
	mixedPan, fade, fadeoutSpeed                         int
	panDirty                                             bool
	released                                             bool
	retriggerCounter, retriggerInterval, retriggerVolume uint8
	globalVolumeSlide                                    uint8
	panSlide, fineVolumeUp, fineVolumeDown               uint8
	relative, fineTune                                   int8
	period, target, outputPeriod, playbackPeriod         int
	vibrato, tremolo                                     modulationState
	previousArpeggio                                     bool
	previousEffect                                       uint8

	up, down, porta, offset, volumeSlide uint8
}

// Replay implements the XM PCM profile.
type Replay[T audio.Sample] struct {
	module              *Module
	channels            []channelState
	speed, globalVolume int
	options             ReplayOptions
	remainingPlays      int
	tempo               int
	wavClockFraction    uint64
	flow                nativeRowFlow
}

// NewReplay builds a typed bank of samples with their instrument envelopes.
func NewReplay[T audio.Sample](m *Module) (*Replay[T], tracker.ReplayConfig[T], error) {
	return NewReplayWithOptions[T](m, ReplayOptions{})
}

// NewReplayWithOptions builds the XM sample bank and replay with the
// selected timing and native restart behavior.
func NewReplayWithOptions[T audio.Sample](m *Module, options ReplayOptions) (*Replay[T], tracker.ReplayConfig[T], error) {
	var config tracker.ReplayConfig[T]
	if m == nil || len(m.Orders) == 0 || m.Channels < 1 || m.Channels > 32 || m.Speed < 1 || m.BPM < 32 {
		return nil, config, errors.New("XM replay requires a parsed song with playable orders")
	}
	if options.AdditionalPlays < 0 {
		return nil, config, errors.New("XM additional play count must be nonnegative")
	}
	config.Channels, config.VoiceLimit = m.Channels, m.Channels
	config.InitialTiming = tracker.TickTiming{
		SecondsPerTick: 2.5 / float64(m.BPM),
		TicksPerRow:    m.Speed,
	}
	for _, order := range m.Orders {
		if int(order) >= len(m.Patterns) || len(m.Patterns[order]) == 0 {
			return nil, config, fmt.Errorf("XM order refers to missing pattern %d", order)
		}
		for _, row := range m.Patterns[order] {
			if len(row) != m.Channels {
				return nil, config, fmt.Errorf("XM pattern %d has a row with the wrong channel count", order)
			}
		}
		config.OrderRows = append(config.OrderRows, len(m.Patterns[order]))
	}
	config.Instruments = make(map[tracker.InstrumentID]synth.Instrument[T])
	for i, inst := range m.Instruments {
		if err := validateEnvelope(inst.Pan); err != nil {
			return nil, config, fmt.Errorf("XM instrument %d pan: %w", i+1, err)
		}
		if err := validateEnvelope(inst.Volume); err != nil {
			return nil, config, fmt.Errorf("XM instrument %d volume: %w", i+1, err)
		}
		for s, sample := range inst.Samples {
			if sample.PCM.Frames() == 0 {
				continue
			}
			voice, err := synth.NewPCMInstrument[T](synth.PCMInstrumentConfig[float64]{
				Samples: sample.PCM, RootHz: 440, Loop: clipLoop(sample),
				PanLaw: synth.PCMSquareRootPan,
				Format: audio.Format{
					RateHz: sampleRate, Layout: audio.Layout{audio.Mono},
					Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64},
				},
			})
			if err != nil {
				return nil, config, fmt.Errorf("XM instrument %d sample %d: %w", i+1, s, err)
			}
			config.Instruments[instrumentID(uint8(i+1), uint8(s))] = voice
		}
	}
	return &Replay[T]{
		module:   m,
		channels: make([]channelState, m.Channels),
		options:  options,
	}, config, nil
}

func instrumentID(inst, slot uint8) tracker.InstrumentID {
	return tracker.InstrumentID(inst)<<8 | tracker.InstrumentID(slot)
}

// Reset clears channel state before a pass through the song.
func (r *Replay[T]) Reset() error {
	clear(r.channels)
	r.speed, r.globalVolume = r.module.Speed, 64
	r.flow = nativeRowFlow{}
	r.remainingPlays, r.tempo, r.wavClockFraction = r.options.AdditionalPlays, r.module.BPM, 0
	for i := range r.channels {
		r.channels[i].pan, r.channels[i].samplePan, r.channels[i].mixedPan = 128, 128, 128
		r.channels[i].panEnvelope.level, r.channels[i].volumeEnv.level = 32*256, fullEnvelope
	}
	return nil
}

// StepTick applies XM row commands and advances slides on later ticks.
func (r *Replay[T]) StepTick(ctx *tracker.TickContext) error {
	pos := ctx.Position()
	pattern := r.module.Orders[pos.Order]
	newRow := pos.Tick == 0 && ctx.RowRepeat() == 0
	if newRow {
		r.flow.loop, r.flow.jump = false, false
		r.flow.order = pos.Order + 1
	}
	for ch, cell := range r.module.Patterns[pattern][pos.Row] {
		var err error
		if newRow {
			err = r.playCell(ctx, ch, cell, readRowNote)
		} else {
			err = r.slide(ctx, ch, cell)
		}
		if err == nil {
			err = r.updateLevels(ctx, ch)
		}
		if err != nil {
			return fmt.Errorf("XM pattern %d row %d channel %d: %w", pattern, pos.Row, ch, err)
		}
	}
	if r.options.FastTrackerWAV {
		if err := ctx.SetTickDuration(r.advanceWAVClock(ctx.RateHz())); err != nil {
			return err
		}
	}
	if newRow {
		return r.commitRowFlow(ctx, len(r.module.Patterns[pattern]))
	}
	return nil
}

type noteAction uint8

const (
	readRowNote noteAction = iota
	retriggerNote
	retriggerInstrument
)

func (r *Replay[T]) playCell(ctx *tracker.TickContext, index int, cell Cell, action noteAction) error {
	state := &r.channels[index]
	ch := tracker.ChannelID(index)
	restorePeriod := false
	if action == readRowNote {
		previousEffect, previousArpeggio := state.previousEffect, state.previousArpeggio
		state.previousEffect, state.previousArpeggio = cell.Effect, cell.Effect == 0 && cell.Param != 0
		restorePeriod = previousArpeggio || (previousEffect == 4 || previousEffect == 6) && cell.Effect != 4 && cell.Effect != 6
	}
	if cell.Effect == 0x0e && cell.Param > 0xd0 && cell.Param <= 0xdf {
		if cell.Instrument != 0 {
			state.instrument = cell.Instrument
		}
		if restorePeriod {
			state.outputPeriod = state.period
		}
		return nil
	}
	if cell.Effect == 0x0e && cell.Param == 0x90 && cell.Note == 0 {
		cell.Note = state.note
	}
	keyOff := cell.Note == 97 || cell.Effect == 0x14 && cell.Param == 0
	if cell.Instrument != 0 {
		state.instrument = cell.Instrument
	}
	if keyOff {
		state.keyOff()
	}
	noteOn := !keyOff && cell.Note > 0 && cell.Note <= 96
	tonePorta := cell.Effect == 3 || cell.Effect == 5 || cell.Volume>>4 == 0xf
	note := state.note
	if noteOn && !tonePorta {
		note, state.note = cell.Note, cell.Note
	}
	var sample *Sample
	var slot uint8
	if note != 0 && state.instrument != 0 && int(state.instrument) <= len(r.module.Instruments) {
		inst := &r.module.Instruments[state.instrument-1]
		slot = inst.Keymap[note-1]
		if int(slot) < len(inst.Samples) {
			sample = &inst.Samples[slot]
		}
	}
	if noteOn && !tonePorta && sample != nil {
		transposed := int(cell.Note) + int(sample.RelativeNote)
		if transposed < 0 || transposed >= 120 {
			state.sample, state.relative = slot, sample.RelativeNote
			noteOn = false
		} else {
			state.samplePan, state.sampleVolume = int(sample.Pan), int(sample.Volume)
		}
	}
	if cell.Instrument != 0 {
		state.setPan(state.samplePan)
		state.setVolume(state.sampleVolume)
	}
	resetInstrument := action == retriggerInstrument || cell.Instrument != 0 && !keyOff
	if resetInstrument {
		state.vibrato.reset()
		state.tremolo.reset()
		state.tremorRemaining, state.tremorOn = 0, false
		if !noteOn || tonePorta {
			state.resetInstrumentEnvelopes()
		}
	}
	if cell.Volume != 0 {
		switch {
		case cell.Volume >= 0x10 && cell.Volume <= 0x50:
			state.setVolume(int(cell.Volume - 0x10))
		case cell.Volume>>4 == 6, cell.Volume>>4 == 7:
		case cell.Volume>>4 == 8:
			state.setVolume(max(0, state.volume-int(cell.Volume&15)))
		case cell.Volume>>4 == 9:
			state.setVolume(min(64, state.volume+int(cell.Volume&15)))
		case cell.Volume>>4 == 0xa:
			module.Remember(&state.vibrato.speed, (cell.Volume&15)*4)
		case cell.Volume>>4 == 0xb:
		case cell.Volume>>4 == 0xc:
			pan := int(cell.Volume&15) * 16
			if action == retriggerInstrument {
				// EDx writes the pan register without requesting a mixer update.
				state.pan = pan
			} else {
				state.setPan(pan)
			}
		case cell.Volume>>4 == 0xd, cell.Volume>>4 == 0xe:
		case cell.Volume>>4 == 0xf:
			module.Remember(&state.porta, (cell.Volume&15)<<4)
		default:
			return fmt.Errorf("unsupported volume-column command %02X", cell.Volume)
		}
	}
	pitchDelta := 0
	switch cell.Effect {
	case 0:
	case 1, 2:
		// These slides remember their parameters on later ticks.
	case 3:
		// The volume column supplies the shared memory when both columns
		// contain tone portamento. Both still slide on later ticks.
		if cell.Volume>>4 != 0xf {
			module.Remember(&state.porta, cell.Param)
		}
	case 4:
		// 4xy updates vibrato memory on its first sliding tick.
	case 5, 6:
		// Combined slides apply on later ticks.
	case 7:
		// 7xy updates tremolo memory on its first sliding tick.
	case 8:
		state.setPan(int(cell.Param))
	case 9:
		if noteOn && !tonePorta && sample != nil && sample.PCM.Frames() > 0 {
			module.Remember(&state.offset, cell.Param)
		}
	case 0xa:
		// Regular volume slides remember their parameters on later ticks.
	case 0xb:
		r.flow.jump = true
		r.flow.order, r.flow.row = int(cell.Param), 0
		if r.flow.order > len(r.module.Orders) {
			r.flow.order = 0
		}
	case 0xc:
		state.setVolume(min(int(cell.Param), 64))
	case 0xd:
		r.flow.jump = true
		r.flow.row = module.DecimalRow(cell.Param)
		if r.flow.row >= 64 {
			r.flow.row = 0
		}
	case 0x0e:
		switch cell.Param >> 4 {
		case 0, 8, 0xf:
			// Reserved extended commands are ignored by FastTracker 2.
		case 1:
			module.Remember(&state.finePitchUp, cell.Param&15)
			pitchDelta = -4 * int(state.finePitchUp)
		case 2:
			module.Remember(&state.finePitchDown, cell.Param&15)
			pitchDelta = 4 * int(state.finePitchDown)
		case 3:
			state.glissando = cell.Param&15 != 0
		case 4:
			state.vibrato.waveform = cell.Param & 15
		case 5, 9:
		case 6:
			r.patternLoop(ctx.Position().Row, state, int(cell.Param&15))
		case 7:
			state.tremolo.waveform = cell.Param & 15
		case 0xa:
			module.Remember(&state.fineVolumeUp, cell.Param&15)
			state.setVolume(min(64, state.volume+int(state.fineVolumeUp)))
		case 0xb:
			module.Remember(&state.fineVolumeDown, cell.Param&15)
			state.setVolume(max(0, state.volume-int(state.fineVolumeDown)))
		case 0xc:
			if cell.Param == 0xc0 {
				state.setVolume(0)
			}
		case 0xd:
		case 0xe:
			if err := ctx.RepeatRow(int(cell.Param & 15)); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported command %02X %02X", cell.Effect, cell.Param)
		}
	case 0x0f:
		switch {
		case cell.Param == 0:
			r.speed = 1
			if err := ctx.SetSpeed(1); err != nil {
				return err
			}
			ctx.EndSong()
		case cell.Param < 32:
			if err := ctx.SetSpeed(int(cell.Param)); err != nil {
				return err
			}
			r.speed = int(cell.Param)
		default:
			r.tempo = int(cell.Param)
			if !r.options.FastTrackerWAV {
				if err := ctx.SetTickDuration(2.5 / float64(r.tempo)); err != nil {
					return err
				}
			}
		}
	case 0x10:
		r.globalVolume = min(64, int(cell.Param))
	case 0x11:
		// Hxy updates memory on later ticks, when it actually slides.
	case 0x14:
		// K00 is handled before volume commands; Kxx waits for its tick.
	case 0x15:
		// Lxx is emitted after a same-row note has been started.
	case 0x19:
		// Pxy updates memory on later ticks, when it actually slides.
	case 0x1b:
		module.Remember(&state.retriggerInterval, cell.Param&15)
		module.Remember(&state.retriggerVolume, cell.Param>>4)
	case 0x1d:
		// Tremor starts counting on the first later tick.
	case 0x21:
		switch cell.Param >> 4 {
		case 1:
			module.Remember(&state.extraPitchUp, cell.Param&15)
			pitchDelta = -int(state.extraPitchUp)
		case 2:
			module.Remember(&state.extraPitchDown, cell.Param&15)
			pitchDelta = int(state.extraPitchDown)
		}
	case 0x12, 0x13, 0x16, 0x17, 0x18, 0x1a, 0x1c, 0x1e, 0x1f, 0x20, 0x22, 0x23:
		// These effect letters have no operation in FastTracker 2.
	default:
		return fmt.Errorf("unsupported command %02X %02X", cell.Effect, cell.Param)
	}
	if (!noteOn || tonePorta) && restorePeriod {
		state.outputPeriod = state.period
	}
	if noteOn && tonePorta {
		if idx := (int(cell.Note)-1+int(state.relative))*16 + (int(state.fineTune) >> 3) + 16; idx >= 0 && idx < len(amigaPeriods) {
			state.target = r.notePeriod(cell.Note, state.relative, state.fineTune)
			switch {
			case state.target == state.period:
				state.portaDirection = 0
			case state.target > state.period:
				state.portaDirection = 1
			default:
				state.portaDirection = 2
			}
		}
	} else if noteOn {
		if sample == nil {
			state.relative, state.fineTune = 0, 0
			state.period = r.notePeriod(cell.Note, 0, 0)
			state.outputPeriod, state.playbackPeriod = state.period, state.period
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		state.setPlayingInstrument(&r.module.Instruments[state.instrument-1])
		if resetInstrument {
			state.resetInstrumentEnvelopes()
		}
		state.relative, state.fineTune, state.sample = sample.RelativeNote, sample.FineTune, slot
		if cell.Effect == 0x0e && cell.Param>>4 == 5 {
			state.fineTune = int8(int(cell.Param&15)*16 - 128)
		}
		if int(cell.Note)+int(state.relative) != 0 {
			state.period = applyPitchDelta(r.notePeriod(cell.Note, state.relative, state.fineTune), pitchDelta)
			state.outputPeriod = state.period
		}
		state.playbackPeriod = state.outputPeriod
		var offset int64
		if cell.Effect == 9 {
			offset = int64(state.offset) * 256
		}
		sampleEnd := int64(sample.PCM.Frames())
		if loop := clipLoop(*sample); loop != nil {
			sampleEnd = loop.EndFrame
		}
		if offset >= sampleEnd {
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		volume := fullEnvelope
		if state.volumeEnv.curve != nil {
			volume = state.volumeEnv.level
		}
		state.gain = r.trackGain(state, volume)
		state.mixedPan = state.pan
		if err := module.TriggerAtOffset(ctx, ch, instrumentID(state.instrument, slot), r.sourceRate(state.outputPeriod, ctx.RateHz()), float64(state.gain)/maxVoiceGain, normalizedPan(state.pan), offset); err != nil {
			return err
		}
	}
	if pitchDelta != 0 && state.period != 0 && (!noteOn || tonePorta) {
		state.period = applyPitchDelta(state.period, pitchDelta)
		state.outputPeriod = state.period
	}
	if cell.Effect == 0x15 {
		state.positionEnvelopes(int(cell.Param))
	}
	if cell.Effect == 0x1b && state.retriggerAtTickZero(cell.Volume) {
		return r.multiRetrigger(ctx, index, cell.Volume)
	}
	return nil
}

func applyPitchDelta(period, delta int) int {
	if delta == 0 {
		return period
	}
	stepped := uint16(period + delta)
	if delta < 0 && int16(stepped) < 1 {
		return 1
	}
	if delta > 0 && int16(stepped) >= 32000 {
		return 31999
	}
	return int(stepped)
}

func (state *channelState) keyOff() {
	state.released = true
	if state.volumeEnv.curve != nil {
		state.volumeEnv.releaseSustain()
	} else {
		// Subsequent volume commands can recover the still-playing cursor.
		state.setVolume(0)
	}
}

func (s *channelState) setPan(pan int) {
	s.pan, s.panDirty = pan, true
}

func (s *channelState) setVolume(volume int) {
	s.volume, s.playbackVolume = volume, volume
}

func (r *Replay[T]) slide(ctx *tracker.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	switch cell.Volume >> 4 {
	case 6:
		state.setVolume(max(0, state.volume-int(cell.Volume&15)))
	case 7:
		state.setVolume(min(64, state.volume+int(cell.Volume&15)))
	case 0xd:
		// FastTracker 2's D0 volume-column command jumps to hard left.
		if step := int(cell.Volume & 15); step != 0 {
			state.setPan(max(0, state.pan-step))
		} else {
			state.setPan(0)
		}
	case 0xe:
		state.setPan(min(255, state.pan+int(cell.Volume&15)))
	}
	columnPeriod := state.outputPeriod
	if cell.Volume>>4 == 0xb {
		module.Remember(&state.vibrato.depth, cell.Volume&15)
		columnPeriod = state.period + state.vibrato.advance(5, state.vibrato.position)
	}
	if cell.Volume>>4 == 0xf {
		columnPeriod = r.tonePortamento(state, columnPeriod)
	}
	state.outputPeriod = int(uint16(columnPeriod))
	if cell.Effect == 0x19 {
		module.Remember(&state.panSlide, cell.Param)
		if right := int(state.panSlide >> 4); right != 0 {
			state.setPan(min(255, state.pan+right))
		} else {
			state.setPan(max(0, state.pan-int(state.panSlide&15)))
		}
	}
	if cell.Effect == 0xa || cell.Effect == 5 || cell.Effect == 6 {
		module.Remember(&state.volumeSlide, cell.Param)
		state.setVolume(module.SlideVolume(state.volume, state.volumeSlide))
	}
	if cell.Effect == 7 {
		module.Remember(&state.tremolo.speed, (cell.Param>>4)*4)
		module.Remember(&state.tremolo.depth, cell.Param&15)
		delta := state.tremolo.advance(6, state.vibrato.position)
		state.playbackVolume = min(64, max(0, state.volume+delta))
	}
	if cell.Effect == 0x1d {
		module.Remember(&state.tremorMemory, cell.Param)
		state.tremorRemaining--
		if state.tremorRemaining < 0 {
			state.tremorOn = !state.tremorOn
			state.tremorRemaining = int(state.tremorMemory & 15)
			if state.tremorOn {
				state.tremorRemaining = int(state.tremorMemory >> 4)
			}
		}
		state.playbackVolume = 0
		if state.tremorOn {
			state.playbackVolume = state.volume
		}
	}
	if cell.Effect == 0x11 {
		module.Remember(&state.globalVolumeSlide, cell.Param)
		r.globalVolume = module.SlideVolume(r.globalVolume, state.globalVolumeSlide)
	}
	if cell.Effect == 0x14 && ctx.Tick() == int(cell.Param&31) {
		state.keyOff()
	}
	if cell.Effect == 0x0e {
		tick, param := ctx.Position().Tick, int(cell.Param&15)
		switch cell.Param >> 4 {
		case 9:
			if param != 0 && tick%param == 0 {
				return r.playCell(ctx, index, Cell{Note: state.note}, retriggerInstrument)
			}
		case 0xc:
			if tick == param {
				state.setVolume(0)
			}
		case 0xd:
			if tick == param {
				if cell.Note == 0 {
					cell.Note = state.note
				}
				if (cell.Volume < 0x10 || cell.Volume > 0x50) && cell.Volume>>4 != 0xc {
					cell.Volume = 0
				}
				cell.Effect, cell.Param = 0, 0
				return r.playCell(ctx, index, cell, retriggerInstrument)
			}
		}
	}
	if cell.Effect == 0x1b {
		if err := r.multiRetrigger(ctx, index, cell.Volume); err != nil {
			return err
		}
	}
	output := state.outputPeriod
	switch cell.Effect {
	case 1:
		module.Remember(&state.up, cell.Param)
		state.period = applyPitchDelta(state.period, -int(state.up)*4)
		output = state.period
	case 2:
		module.Remember(&state.down, cell.Param)
		state.period = applyPitchDelta(state.period, int(state.down)*4)
		output = state.period
	case 3, 5:
		output = r.tonePortamento(state, output)
	}
	switch cell.Effect {
	case 0:
		if cell.Param != 0 {
			remaining := (r.speed - ctx.Position().Tick) & 31
			output = r.arpeggioPeriod(state, remaining, cell.Param)
		}
	case 4:
		module.Remember(&state.vibrato.speed, (cell.Param>>4)*4)
		module.Remember(&state.vibrato.depth, cell.Param&15)
		output = state.period + state.vibrato.advance(5, state.vibrato.position)
	case 6:
		output = state.period + state.vibrato.advance(5, state.vibrato.position)
	}
	state.outputPeriod = int(uint16(output))
	return nil
}

func (r *Replay[T]) tonePortamento(state *channelState, previous int) int {
	speed := int(state.porta) * 4
	switch state.portaDirection {
	case 1:
		state.period = min(state.target, state.period+speed)
	case 2:
		state.period = max(state.target, state.period-speed)
		if state.period == state.target {
			state.portaDirection = 1
		}
	default:
		return previous
	}
	if state.glissando {
		return r.quantizedPeriod(state, 0)
	}
	return state.period
}

func (r *Replay[T]) notePeriod(note uint8, relative, fineTune int8) int {
	key := int(note) - 49 + int(relative)
	if r.module.Flags&1 != 0 {
		return max(1, 4608-key*64-(int(fineTune)>>3)*4)
	}
	// This index uses the same finetune quantization as linear periods.
	index := (int(note)-1+int(relative))*16 + (int(fineTune) >> 3) + 16
	if index >= 0 && index < len(amigaPeriods) {
		return max(1, int(amigaPeriods[index]))
	}
	semitones := float64(key) + float64(fineTune)/128
	return max(1, int(math.Round(1712*math.Exp2(-semitones/12))))
}

func (r *Replay[T]) sourceRate(period, outputRate int) float64 {
	if period == 0 {
		return 0
	}
	linear := r.module.Flags&1 != 0
	if r.options.FastTrackerWAV {
		return fastTrackerSourceRate(period, outputRate, linear)
	}
	if linear {
		return sampleRate * math.Exp2(float64(4608-period)/768)
	}
	return sampleRate * 1712 / float64(period)
}
