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
const Profile = "XM 1.04 PCM with keymaps and volume envelopes"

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
		Title: module.Name(h[17:37]), Tracker: module.Name(h[38:58]), Version: module.U16(h[58:]),
		Restart: module.U16(h[66:]), Channels: module.U16(h[68:]), Flags: module.U16(h[74:]),
		Speed: module.U16(h[76:]), BPM: module.U16(h[78:]),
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
	e := Envelope{Sustain: indices[0], LoopStart: indices[1], LoopEnd: indices[2], Flags: flags}
	if count > 12 {
		return e, errors.New("too many envelope points")
	}
	for i := range int(count) {
		e.Points = append(e.Points, EnvelopePoint{Tick: module.U16(data[4*i:]), Value: module.U16(data[4*i+2:])})
	}
	if flags&1 != 0 {
		if count == 0 || flags&2 != 0 && e.Sustain >= count ||
			flags&4 != 0 && (e.LoopEnd >= count || e.LoopStart > e.LoopEnd) {
			return e, errors.New("invalid envelope loop or sustain index")
		}
		for i, point := range e.Points {
			if point.Value > 64 || (i == 0 && point.Tick != 0) || (i > 0 && point.Tick <= e.Points[i-1].Tick) {
				return e, fmt.Errorf("invalid envelope point %d", i)
			}
		}
	}
	return e, nil
}

func readSample(h, data []byte, offset int64, budget *int64) (Sample, error) {
	s := Sample{
		Name: module.Name(h[18:]), Length: module.U32(h), LoopStart: module.U32(h[4:]), LoopLength: module.U32(h[8:]),
		Volume: h[12], FineTune: int8(h[13]), Type: h[14], Pan: h[15], RelativeNote: int8(h[16]), Reserved: h[17],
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
	loop := &synth.SampleLoop{StartFrame: s.LoopStart / width, EndFrame: (s.LoopStart + s.LoopLength) / width}
	if s.Type&3 == 2 {
		loop.Mode = synth.LoopPingPong
	}
	return loop
}

func pointEnvelope(e Envelope) (synth.Envelope, error) {
	if e.Flags&1 == 0 {
		return nil, nil
	}
	if len(e.Points) == 0 || e.Flags&2 != 0 && int(e.Sustain) >= len(e.Points) ||
		e.Flags&4 != 0 && (int(e.LoopEnd) >= len(e.Points) || e.LoopStart > e.LoopEnd) {
		return nil, errors.New("invalid volume envelope")
	}
	curve := synth.PointEnvelope{Points: make([]synth.EnvelopePoint, len(e.Points))}
	for i, point := range e.Points {
		curve.Points[i] = synth.EnvelopePoint{Tick: point.Tick, Value: float64(point.Value) / 64}
	}
	if e.Flags&2 != 0 {
		tick := e.Points[e.Sustain].Tick
		curve.Sustain = &synth.EnvelopeLoop{StartTick: tick, EndTick: tick}
	}
	if e.Flags&4 != 0 {
		curve.Loop = &synth.EnvelopeLoop{StartTick: e.Points[e.LoopStart].Tick, EndTick: e.Points[e.LoopEnd].Tick}
	}
	_, err := curve.NewState(sampleRate)
	return curve, err
}

type channelState struct {
	instrument, note, sample               uint8
	gain, volume, playbackVolume           int
	pan, samplePan                         int
	finePitchUp, finePitchDown             uint8
	extraPitchUp, extraPitchDown           uint8
	globalVolumeSlide                      uint8
	panSlide, fineVolumeUp, fineVolumeDown uint8
	relative, fineTune                     int8
	period, target, playbackPeriod         int
	vibrato, tremolo                       modulationState
	previousArpeggio                       bool
	previousEffect                         uint8
	volumeEnvelope                         bool
	up, down, porta, offset, volumeSlide   uint8
}

// Replay implements the XM PCM profile.
type Replay[T audio.Sample] struct {
	module              *Module
	channels            []channelState
	speed, globalVolume int
}

// NewReplay builds a typed bank of samples with their instrument envelopes.
func NewReplay[T audio.Sample](m *Module) (*Replay[T], tracker.ReplayConfig[T], error) {
	var config tracker.ReplayConfig[T]
	if m == nil || len(m.Orders) == 0 || m.Channels < 1 || m.Channels > 32 || m.Speed < 1 || m.BPM < 32 {
		return nil, config, errors.New("XM replay requires a parsed song with playable orders")
	}
	config.Channels, config.VoiceLimit = m.Channels, m.Channels
	config.InitialTiming = tracker.TickTiming{SecondsPerTick: 2.5 / float64(m.BPM), TicksPerRow: m.Speed}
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
		envelope, err := pointEnvelope(inst.Volume)
		if err != nil {
			return nil, config, fmt.Errorf("XM instrument %d: %w", i+1, err)
		}
		for s, sample := range inst.Samples {
			if sample.PCM.Samples() == 0 {
				continue
			}
			voice, err := synth.NewPCMInstrument[T](synth.PCMInstrumentConfig[float64]{
				Samples: sample.PCM, RootHz: 440, Loop: clipLoop(sample),
				Envelope: envelope, PanLaw: synth.PCMSquareRootPan,
				Format: audio.PCMFormat{
					RateHz: sampleRate, Layout: audio.ChannelLayout{audio.Mono},
					Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 64},
				},
			})
			if err != nil {
				return nil, config, fmt.Errorf("XM instrument %d sample %d: %w", i+1, s, err)
			}
			config.Instruments[instrumentID(uint8(i+1), uint8(s))] = voice
		}
	}
	return &Replay[T]{module: m, channels: make([]channelState, m.Channels)}, config, nil
}

func instrumentID(inst, slot uint8) tracker.InstrumentID {
	return tracker.InstrumentID(inst)<<8 | tracker.InstrumentID(slot)
}

// Reset clears channel state before a pass through the song.
func (r *Replay[T]) Reset() error {
	clear(r.channels)
	r.speed, r.globalVolume = r.module.Speed, 64
	for i := range r.channels {
		r.channels[i].pan, r.channels[i].samplePan = 128, 128
	}
	return nil
}

// StepTick applies XM row commands and advances slides on later ticks.
func (r *Replay[T]) StepTick(ctx *tracker.TickContext) error {
	pos := ctx.Position()
	pattern := r.module.Orders[pos.Order]
	for ch, cell := range r.module.Patterns[pattern][pos.Row] {
		var err error
		if pos.Tick == 0 {
			err = r.playCell(ctx, ch, cell)
		} else {
			err = r.slide(ctx, ch, cell)
		}
		if err == nil {
			err = r.updateGain(ctx, ch)
		}
		if err != nil {
			return fmt.Errorf("XM pattern %d row %d channel %d: %w", pattern, pos.Row, ch, err)
		}
	}
	return nil
}

func (r *Replay[T]) playCell(ctx *tracker.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	ch := tracker.ChannelID(index)
	previousEffect, previousArpeggio := state.previousEffect, state.previousArpeggio
	state.previousEffect, state.previousArpeggio = cell.Effect, cell.Effect == 0 && cell.Param != 0
	restorePeriod := previousArpeggio || (previousEffect == 4 || previousEffect == 6) && cell.Effect != 4 && cell.Effect != 6
	if cell.Effect == 0x0e && cell.Param > 0xd0 && cell.Param <= 0xdf {
		if cell.Instrument != 0 {
			state.instrument = cell.Instrument
		}
		if restorePeriod {
			return r.emitPeriod(ctx, ch, state, state.period)
		}
		return nil
	}
	if cell.Effect == 0x0e && cell.Param == 0x90 && cell.Note == 0 {
		cell.Note = state.note
	}
	if cell.Instrument != 0 {
		if cell.Note != 97 {
			state.vibrato.reset()
			state.tremolo.reset()
		}
		state.instrument = cell.Instrument
	}
	noteOn := cell.Note > 0 && cell.Note <= 96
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
	oldPan := state.pan
	if noteOn && !tonePorta && sample != nil && sample.PCM.Samples() > 0 {
		state.samplePan = int(sample.Pan)
	}
	if cell.Instrument != 0 {
		state.pan = state.samplePan
	}
	if cell.Instrument != 0 && sample != nil {
		state.setVolume(int(sample.Volume))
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
			state.pan = int(cell.Volume&15) * 16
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
	case 1:
		module.Remember(&state.up, cell.Param)
	case 2:
		module.Remember(&state.down, cell.Param)
	case 3:
		// The volume column supplies the shared memory when both columns
		// contain tone portamento. Both still slide on later ticks.
		if cell.Volume>>4 != 0xf {
			module.Remember(&state.porta, cell.Param)
		}
	case 4:
		// 4xy updates vibrato memory on its first sliding tick.
	case 5, 6:
		module.Remember(&state.volumeSlide, cell.Param)
	case 7:
		// 7xy updates tremolo memory on its first sliding tick.
	case 8:
		state.pan = int(cell.Param)
	case 9:
		if noteOn && !tonePorta && sample != nil && sample.PCM.Samples() > 0 {
			module.Remember(&state.offset, cell.Param)
		}
	case 0xa:
		module.Remember(&state.volumeSlide, cell.Param)
	case 0xb:
		if int(cell.Param) >= len(r.module.Orders) {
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
		state.setVolume(min(int(cell.Param), 64))
	case 0xd:
		row := module.DecimalRow(cell.Param)
		if row >= 64 {
			row = 0
		}
		if err := ctx.BreakPattern(row); err != nil {
			return err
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
		case 4:
			state.vibrato.waveform = cell.Param & 15
		case 5, 9:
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
		default:
			return fmt.Errorf("unsupported command %02X %02X", cell.Effect, cell.Param)
		}
	case 0x0f:
		switch {
		case cell.Param == 0:
			ctx.EndSong()
		case cell.Param < 32:
			if err := ctx.SetSpeed(int(cell.Param)); err != nil {
				return err
			}
			r.speed = int(cell.Param)
		default:
			if err := ctx.SetTickDuration(2.5 / float64(cell.Param)); err != nil {
				return err
			}
		}
	case 0x10:
		r.globalVolume = min(64, int(cell.Param))
	case 0x11:
		// Hxy updates memory on later ticks, when it actually slides.
	case 0x19:
		// Pxy updates memory on later ticks, when it actually slides.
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
	if (!noteOn || tonePorta) && state.pan != oldPan {
		if err := module.Emit(ctx, ch, synth.SetPanAt(ctx.Frame(), state.normalizedPan())); err != nil {
			return err
		}
	}
	if (!noteOn || tonePorta) && restorePeriod {
		if err := r.emitPeriod(ctx, ch, state, state.period); err != nil {
			return err
		}
	}
	if cell.Note == 97 {
		if !state.volumeEnvelope {
			state.setVolume(0)
		}
		return module.Emit(ctx, ch, synth.ReleaseAt(ctx.Frame()))
	}
	if noteOn && tonePorta {
		if state.period != 0 {
			state.target = r.notePeriod(cell.Note, state.relative, state.fineTune)
		}
	} else if noteOn {
		if sample == nil || sample.PCM.Samples() == 0 {
			state.period, state.playbackPeriod = 0, 0
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		state.volumeEnvelope = r.module.Instruments[state.instrument-1].Volume.Flags&1 != 0
		state.relative, state.fineTune, state.sample = sample.RelativeNote, sample.FineTune, slot
		if cell.Effect == 0x0e && cell.Param>>4 == 5 {
			state.fineTune = int8(int(cell.Param&15)*16 - 128)
		}
		state.period = applyPitchDelta(r.notePeriod(cell.Note, state.relative, state.fineTune), pitchDelta)
		state.playbackPeriod = state.period
		var offset int64
		if cell.Effect == 9 {
			offset = int64(state.offset) * 256
		}
		if offset >= int64(sample.PCM.Samples()) {
			return module.Emit(ctx, ch, synth.CutAt(ctx.Frame()))
		}
		state.gain = state.playbackVolume * r.globalVolume
		return module.TriggerAtOffset(ctx, ch, instrumentID(state.instrument, slot), r.sourceRate(state.period), float64(state.gain)/4096, state.normalizedPan(), offset)
	}
	if pitchDelta != 0 && state.period != 0 {
		state.period = applyPitchDelta(state.period, pitchDelta)
		return r.emitPeriod(ctx, ch, state, state.period)
	}
	return nil
}

func applyPitchDelta(period, delta int) int {
	if delta == 0 {
		return period
	}
	if delta < 0 {
		return max(1, period+delta)
	}
	return min(31999, period+delta)
}

func (s *channelState) setVolume(volume int) {
	s.volume, s.playbackVolume = volume, volume
}

func (r *Replay[T]) updateGain(ctx *tracker.TickContext, index int) error {
	state := &r.channels[index]
	gain := state.playbackVolume * r.globalVolume
	if state.gain == gain {
		return nil
	}
	state.gain = gain
	return module.Emit(ctx, tracker.ChannelID(index), synth.SetGainAt(ctx.Frame(), float64(gain)/4096))
}

func (s *channelState) normalizedPan() float64 {
	return float64(s.pan-128) / 128
}

func (r *Replay[T]) emitPeriod(ctx *tracker.TickContext, ch tracker.ChannelID, state *channelState, period int) error {
	if state.playbackPeriod == period || period <= 0 {
		return nil
	}
	state.playbackPeriod = period
	return module.SetSourceRate(ctx, ch, r.sourceRate(period))
}

func (r *Replay[T]) slide(ctx *tracker.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	ch := tracker.ChannelID(index)
	oldPan := state.pan
	switch cell.Volume >> 4 {
	case 6:
		state.setVolume(max(0, state.volume-int(cell.Volume&15)))
	case 7:
		state.setVolume(min(64, state.volume+int(cell.Volume&15)))
	case 0xd:
		// FastTracker 2's D0 volume-column command jumps to hard left.
		if step := int(cell.Volume & 15); step != 0 {
			state.pan = max(0, state.pan-step)
		} else {
			state.pan = 0
		}
	case 0xe:
		state.pan = min(255, state.pan+int(cell.Volume&15))
	}
	if cell.Effect == 0x19 {
		module.Remember(&state.panSlide, cell.Param)
		if right := int(state.panSlide >> 4); right != 0 {
			state.pan = min(255, state.pan+right)
		} else {
			state.pan = max(0, state.pan-int(state.panSlide&15))
		}
	}
	if state.pan != oldPan {
		if err := module.Emit(ctx, ch, synth.SetPanAt(ctx.Frame(), state.normalizedPan())); err != nil {
			return err
		}
	}
	if cell.Effect == 0xa || cell.Effect == 5 || cell.Effect == 6 {
		state.setVolume(module.SlideVolume(state.volume, state.volumeSlide))
	}
	if cell.Effect == 7 {
		module.Remember(&state.tremolo.speed, (cell.Param>>4)*4)
		module.Remember(&state.tremolo.depth, cell.Param&15)
		delta := state.tremolo.advance(6, state.vibrato.position)
		state.playbackVolume = min(64, max(0, state.volume+delta))
	}
	if cell.Effect == 0x11 {
		module.Remember(&state.globalVolumeSlide, cell.Param)
		r.globalVolume = module.SlideVolume(r.globalVolume, state.globalVolumeSlide)
	}
	if cell.Effect == 0x0e {
		tick, param := ctx.Position().Tick, int(cell.Param&15)
		switch cell.Param >> 4 {
		case 9:
			if param != 0 && tick%param == 0 {
				return r.playCell(ctx, index, Cell{Note: state.note})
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
				return r.playCell(ctx, index, cell)
			}
		}
	}
	if state.period == 0 {
		return nil
	}
	old := state.period
	output := state.playbackPeriod
	if cell.Volume>>4 == 0xb {
		module.Remember(&state.vibrato.depth, cell.Volume&15)
		output = state.period + state.vibrato.advance(5, state.vibrato.position)
	}
	if cell.Volume>>4 == 0xf && state.target != 0 {
		state.period = module.Approach(state.period, state.target, int(state.porta)*4)
	}
	switch cell.Effect {
	case 1:
		state.period = max(1, state.period-int(state.up)*4)
	case 2:
		state.period = min(32767, state.period+int(state.down)*4)
	case 3, 5:
		if state.target != 0 {
			state.period = module.Approach(state.period, state.target, int(state.porta)*4)
		}
	}
	if old != state.period {
		output = state.period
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
	return r.emitPeriod(ctx, ch, state, max(1, output))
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

func (r *Replay[T]) sourceRate(period int) float64 {
	if r.module.Flags&1 != 0 {
		return sampleRate * math.Exp2(float64(4608-period)/768)
	}
	return sampleRate * 1712 / float64(period)
}
