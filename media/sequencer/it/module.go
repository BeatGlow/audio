package it

import (
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

// ProfileName is the name of the supported playback profile.
const ProfileName = "Impulse Tracker PCM sample and instrument modes"

const (
	headerChannels = 64
	channels       = 127
)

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
	ChannelPan, ChannelVolume                                        [headerChannels]uint8
	Orders                                                           []uint8
	PlayableOrders                                                   []int
	InstrumentOffsets                                                []int64
	Instruments                                                      []Instrument
	Patterns                                                         []Pattern
	Samples                                                          []Sample
	macros                                                           [144]string
}

// Load reads a module of at most 256 MiB.
func Load(r io.Reader) (*Module, error) {
	data, err := module.Read(r)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse validates IT orders, packed patterns, instruments and PCM.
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
		m.GlobalVolume > 128 || m.Speed == 0 || m.BPM < 31 || m.Separation > 128 {
		return nil, errors.New("invalid IT counts, timing or global levels")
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
	if err := m.readMacros(data, 192+int64(len(tables))); err != nil {
		return nil, fmt.Errorf("IT MIDI macros: %w", err)
	}
	m.Orders = append([]uint8(nil), tables[:orderCount]...)
	m.PlayableOrders, err = module.Orders(m.Orders, patternCount)
	if err != nil {
		return nil, err
	}
	pointers := tables[orderCount:]
	m.InstrumentOffsets = make([]int64, instrumentCount)
	m.Instruments = make([]Instrument, instrumentCount)
	for i := range m.InstrumentOffsets {
		offset := module.U32(pointers)
		m.InstrumentOffsets[i], pointers = offset, pointers[4:]
		if offset == 0 {
			continue
		}
		m.Instruments[i], err = readInstrument(data, offset, m.CompatibleVersion)
		if err != nil {
			return nil, fmt.Errorf("IT instrument %d: %w", i+1, err)
		}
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
	selected, sampleVolume, note, sample, playingInstrument     uint8
	volume, channelVolume                                       int
	pan, hostPan, panMotion                                     float64
	period, target                                              float64
	pendingVariation                                            bool
	hasPitch, hasTarget                                         bool
	activeRate                                                  int64
	effectPorta                                                 uint8
	pitch, porta, offset, highOffset, volumeSlide, columnVolume uint8
	channelSlide, panSlide, globalSlide, tempo, special         uint8
	loopStart, loopCount                                        int
	retrigCounter, tremorRemaining                              int
	retrig, arpeggio, tremor                                    uint8
	tremorOn                                                    bool
	vibrato, tremolo, panbrello                                 oscillator
	wavSlot                                                     int
	cutoff, resonance, macro                                    uint8
	surround, hostSurround, explicitPan                         bool
	voice                                                       voiceState
	suppressed, delayedNoteActive                               bool
	rowSpecial                                                  uint8
}

type rowState struct {
	delay, extra, loop    int
	forceAdvance, looping bool
	delayed               bool
}

// Replay implements the IT PCM sample and instrument profiles.
type Replay[T audio.Sample] struct {
	module                     *Module
	orders                     []int
	channels                   [channels]channelState
	row                        rowState
	speed, tempo, globalVolume int
	pendingJump, pendingBreak  int
	randomA, randomB           uint16
	tails                      []voiceState
	wavSlots                   [instrumentVoiceLimit]wavMixerSlot
	wavClips                   []*synth.PCMInstrument[T, float64]
	lastCarry                  voiceState
	cutVoices                  []voiceState
	options                    replayOptions
	wavFraction                uint32
	macroStep, macroType       uint8
	visited                    [][4]uint64
	stoppedAtRestart           bool
}

type replayOptions struct {
	ImpulseTrackerWAV bool
	StopAfterLoop     bool
}

// Option adjusts how [NewReplay] builds an IT replay.
type Option func(*replayOptions)

// WithImpulseTrackerWAV uses the original WAV driver's clock and PCM mixer.
func WithImpulseTrackerWAV() Option {
	return func(o *replayOptions) { o.ImpulseTrackerWAV = true }
}

// WithStopAfterLoop ends playback when a position jump attempts to re-enter
// a row already visited in this pass. Pattern-loop commands still run.
func WithStopAfterLoop() Option {
	return func(o *replayOptions) { o.StopAfterLoop = true }
}

// NewReplay builds a native IT replay: the native-channel configuration and a
// bank of PCM samples. Without options it uses the default clock.
func NewReplay[T audio.Sample](m *Module, opts ...Option) (*Replay[T], sequencer.ReplayConfig[T], error) {
	var options replayOptions
	for _, opt := range opts {
		opt(&options)
	}
	var config sequencer.ReplayConfig[T]
	if m == nil || m.Speed == 0 || m.BPM < 31 {
		return nil, config, errors.New("IT replay requires a parsed song with valid timing")
	}
	orders, err := module.Orders(m.Orders, len(m.Patterns))
	if err != nil {
		return nil, config, err
	}
	config.Channels, config.VoiceLimit = channels, channels
	if m.Flags&4 != 0 {
		config.VoiceLimit = instrumentVoiceLimit
	}
	if options.ImpulseTrackerWAV {
		config.VoiceLimit += channels
		config.WrapWAVMixAccumulator = true
	}
	config.InitialTiming = sequencer.TickTiming{SecondsPerTick: 2.5 / float64(m.BPM), TicksPerRow: int(m.Speed)}
	for _, order := range orders {
		rows := len(m.Patterns[m.Orders[order]])
		if rows == 0 || rows > 200 {
			return nil, config, fmt.Errorf("IT order %d has an invalid pattern length %d", order, rows)
		}
		config.OrderRows = append(config.OrderRows, rows)
	}
	config.Instruments = make(map[sequencer.InstrumentID]synth.Instrument[T])
	replay := &Replay[T]{module: m, orders: orders, options: options}
	if options.ImpulseTrackerWAV && m.Flags&4 != 0 {
		replay.wavClips = make([]*synth.PCMInstrument[T, float64], len(m.Samples))
	}
	for i, sample := range m.Samples {
		if sample.PCM.Frames() == 0 {
			continue
		}
		loop, sustain, err := sample.loops()
		if err != nil {
			return nil, config, fmt.Errorf("IT sample %d: %w", i+1, err)
		}
		// Key-off leaves the sustain loop without stopping sample-mode PCM.
		// A normal loop continues until a cut, a new note, or the song ends.
		envelope := synth.PointEnvelope{Points: []synth.EnvelopePoint{{Value: 1}}}
		pcm := sample.PCM
		layout := audio.Layout{audio.Mono}
		mixer := synth.PCMLinear
		if options.ImpulseTrackerWAV {
			mixer = synth.PCMImpulseTracker
			// The original WAV driver reads the first plane of stereo IT samples.
			pcm = pcm[:1]
		} else if pcm.Channels() == 2 {
			layout = audio.Layout{audio.FrontLeft, audio.FrontRight}
		}
		voice, err := synth.NewPCMInstrument[T](synth.PCMInstrumentConfig[float64]{
			Samples: pcm, RootHz: 440, Loop: loop, SustainLoop: sustain, Envelope: envelope, Mixer: mixer, TrackerMono: m.Flags&1 == 0,
			Format: audio.Format{RateHz: int(sample.C5Speed), Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 64}},
		})
		if err != nil {
			return nil, config, fmt.Errorf("IT sample %d: %w", i+1, err)
		}
		config.Instruments[sequencer.InstrumentID(i+1)] = voice
		if replay.wavClips != nil {
			replay.wavClips[i] = voice
		}
	}
	if options.StopAfterLoop {
		replay.visited = make([][4]uint64, len(orders))
	}
	return replay, config, nil
}

// Reset restores the header's channel state before a pass through the song.
func (r *Replay[T]) Reset() error {
	clear(r.channels[:])
	clear(r.wavSlots[:])
	clear(r.visited)
	r.stoppedAtRestart = false
	r.tails = r.tails[:0]
	r.lastCarry = voiceState{}
	r.cutVoices = r.cutVoices[:0]
	r.speed, r.tempo, r.globalVolume = int(r.module.Speed), int(r.module.BPM), int(r.module.GlobalVolume)
	r.row = rowState{loop: -1}
	r.pendingJump, r.pendingBreak = -1, -1
	r.macroStep, r.macroType = 0, 0
	r.randomA, r.randomB, r.wavFraction = 0x1234, 0x5678, 0
	for i := range r.channels {
		state := &r.channels[i]
		state.channelVolume, state.cutoff = 64, 127
		state.wavSlot = -1
		if i < headerChannels {
			state.channelVolume = int(min(r.module.ChannelVolume[i], 64))
			if pan := r.module.ChannelPan[i]; r.module.Flags&1 != 0 && pan <= 64 {
				state.pan, state.hostPan = float64(pan)/32-1, float64(pan)/32-1
			}
			state.surround = r.module.ChannelPan[i]&127 == 100
			state.hostSurround = state.surround
		}
	}
	return nil
}

// StoppedAtRestart reports whether StopAfterLoop ended the current pass
// at a jump to a previously played row.
func (r *Replay[T]) StoppedAtRestart() bool {
	return r.stoppedAtRestart
}

// StepTick applies IT sample-mode row commands and later-tick slides.
func (r *Replay[T]) StepTick(ctx *sequencer.TickContext) error {
	pos := ctx.Position()
	pattern := r.module.Orders[r.orders[pos.Order]]
	tempo := r.tempo
	if pos.Tick == 0 {
		r.row = rowState{loop: -1}
		if r.visited != nil {
			r.visited[pos.Order][pos.Row/64] |= 1 << (pos.Row % 64)
		}
	}
	r.pruneTails(ctx)
	for ch, cell := range r.module.Patterns[pattern][pos.Row] {
		state := &r.channels[ch]
		if cell.Mask == 0 || r.muted(ch) {
			continue
		}
		var err error
		if pos.Tick == 0 {
			state.rowSpecial, state.suppressed, state.delayedNoteActive = 0, false, false
			note, selected := state.note, state.selected
			if cell.has(1) {
				note, state.note = cell.Note, cell.Note
			}
			if cell.has(2) && cell.Instrument != 0 {
				selected = cell.Instrument
			}
			if r.module.Flags&4 != 0 && cell.Mask&0x33 != 0 && selected != 0 && note < 120 {
				if slot, _, _ := r.resolveNote(selected, note); slot == 0 {
					state.selected, state.suppressed = selected, true
					continue
				}
			}
			if cell.has(8) && cell.Command == 19 {
				module.Remember(&state.special, cell.Param)
				state.rowSpecial = state.special
			}
			if state.rowSpecial>>4 == 0xd && cell.has(2) && cell.Instrument != 0 {
				state.selected = cell.Instrument
			}
			if state.rowSpecial>>4 != 0xd {
				err = r.playCell(ctx, ch, cell)
				if err == nil {
					if state.rowSpecial>>4 == 7 {
						err = r.instrumentControl(ctx, ch, state.rowSpecial&15)
					}
					if cell.has(8) && cell.Command == 26 {
						r.applyMacro(ctx, ch, cell.Param)
					}
				}
			}
		} else if !state.suppressed {
			if r.effectTick(pos.Tick) != 0 {
				err = r.slide(ctx, ch, cell)
			} else {
				state.delayedNoteActive = false
				if cell.has(8) && cell.Command != 1 && cell.Command != 2 && cell.Command != 3 && cell.Command != 19 {
					effect := cell
					effect.Mask &= 0x88
					err = r.playCell(ctx, ch, effect)
				}
			}
		}
		if err != nil {
			return fmt.Errorf("IT pattern %d row %d channel %d: %w", pattern, pos.Row, ch, err)
		}
	}
	if err := r.advanceCutVoices(ctx); err != nil {
		return err
	}
	for ch, cell := range r.module.Patterns[pattern][pos.Row] {
		if !r.muted(ch) {
			if cell.Mask != 0 && r.channels[ch].suppressed {
				cell = Cell{}
			} else if pos.Tick != 0 && r.effectTick(pos.Tick) == 0 {
				cell.Mask &= 0x88
			}
			if cell.has(8) && cell.Command == 19 && r.channels[ch].rowSpecial>>4 == 0xd && !r.channels[ch].delayedNoteActive {
				cell.Mask &^= 0x44
			}
			if err := r.renderTick(ctx, ch, cell); err != nil {
				return fmt.Errorf("IT pattern %d row %d channel %d modulation: %w", pattern, pos.Row, ch, err)
			}
		}
	}
	for i := range r.tails {
		voice := &r.tails[i]
		gain := voice.gain * float64(r.globalVolume)
		if err := r.advanceVoice(ctx, voice, gain, voice.pan, voice.baseFrequency); err != nil {
			return err
		}
	}
	r.cutVoices = r.cutVoices[:0]
	if r.options.ImpulseTrackerWAV {
		rate := ctx.RateHz()
		numerator := 2*rate + rate/2
		fraction := r.wavFraction + uint32(numerator%r.tempo)
		frames := numerator / r.tempo
		if fraction < r.wavFraction {
			frames++
		}
		r.wavFraction = fraction
		if err := ctx.SetTickDuration(float64(frames) / float64(rate)); err != nil {
			return err
		}
	} else if tempo != r.tempo {
		if err := ctx.SetTickDuration(2.5 / float64(r.tempo)); err != nil {
			return err
		}
	}
	if pos.Tick != 0 {
		return nil
	}
	if r.row.loop >= 0 {
		if err := ctx.LoopRow(r.row.loop); err != nil {
			return err
		}
	} else if r.row.forceAdvance || pos.Row+1 == len(r.module.Patterns[pattern]) {
		order := pos.Order + 1
		if r.pendingJump >= 0 {
			order = r.pendingJump
		}
		row := max(0, r.pendingBreak)
		if order < len(r.orders) && row >= len(r.module.Patterns[r.module.Orders[r.orders[order]]]) {
			row = 0
		}
		if r.pendingJump >= 0 {
			if r.visited != nil && r.visited[order][row/64]&(1<<(row%64)) != 0 {
				r.stoppedAtRestart = true
				ctx.EndSong()
			} else if err := ctx.JumpOrder(order); err != nil {
				return err
			}
		}
		if r.pendingBreak >= 0 || r.row.forceAdvance && r.pendingJump < 0 {
			if err := ctx.BreakPattern(row); err != nil {
				return err
			}
		}
		r.pendingJump, r.pendingBreak = -1, -1
	}
	if r.row.delay != 0 || r.row.extra != 0 {
		return ctx.ExtendRow(r.row.delay*(r.speed+r.row.extra) + r.row.extra)
	}
	return nil
}

func (r *Replay[T]) playCell(ctx *sequencer.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	volumeCommand, volumeParam := cell.volumeEffect()
	tonePorta := cell.has(8) && (cell.Command == 7 || cell.Command == 12) || volumeCommand == 7
	if cell.has(8) && cell.Command == 7 {
		r.rememberPitch(state, 7, cell.Param)
	}
	if cell.has(8) && (cell.Command == 7 || cell.Command == 12) {
		state.effectPorta = r.portaSpeed(state)
	}
	instrumentChange := cell.has(2) && cell.Instrument != 0
	if cell.has(1) {
		state.note = cell.Note
	}
	voiceActive := state.voice.id != 0 && ctx.VoicePresent(state.voice.id)
	// Native portamento initializes the instrument but leaves its random
	// volume and pan pending until the normal row initializer runs.
	if state.pendingVariation && (!tonePorta || !voiceActive) {
		defer func() {
			if state.pendingVariation {
				r.applyInstrumentVariation(state, &state.voice)
			}
		}()
	}
	if instrumentChange {
		state.selected = cell.Instrument
	}
	playing := state.sample
	if r.module.Flags&4 != 0 {
		playing = state.playingInstrument
	}
	noteOn := state.note < 120 && (cell.has(1) || instrumentChange && (!voiceActive || state.selected != playing))
	sampleNumber, mappedNote, instrument := r.resolveNote(state.selected, state.note)
	var sample *Sample
	if sampleNumber != 0 && int(sampleNumber) <= len(r.module.Samples) {
		sample = &r.module.Samples[sampleNumber-1]
	}
	state.explicitPan = false
	// A volume-column pan restores the host flags captured before the note
	// was allocated, so it only consumes variation already pending.
	skipVariation := cell.has(4) && cell.Volume >= 128 && cell.Volume <= 192 && !state.pendingVariation
	if tonePorta && voiceActive && instrumentChange && r.module.Flags&32 != 0 && state.sample > 0 {
		sampleNumber = state.sample
		sample = &r.module.Samples[sampleNumber-1]
	}
	if sample != nil {
		if instrumentChange {
			state.volume = int(sample.Volume)
		}
		if noteOn && (!tonePorta || !voiceActive) {
			state.sampleVolume = sample.GlobalVolume
			state.resetNotePan(instrument, sample)
		}
	}
	if cell.has(4) {
		switch {
		case cell.Volume <= 64:
			state.volume = int(cell.Volume)
		case cell.Volume >= 128 && cell.Volume <= 192:
			state.setPan(float64(int(cell.Volume)-160)/32, false)
		case volumeCommand == 4 || volumeCommand == volumeFineUp || volumeCommand == volumeFineDown:
			module.Remember(&state.columnVolume, volumeParam)
			switch volumeCommand {
			case volumeFineUp:
				state.volume = min(64, state.volume+int(state.columnVolume))
			case volumeFineDown:
				state.volume = max(0, state.volume-int(state.columnVolume))
			}
		case volumeCommand == volumeVibrato:
			module.Remember(&state.vibrato.depth, volumeParam*4)
		case volumeCommand != 0:
			r.rememberPitch(state, volumeCommand, volumeParam)
			if volumeCommand == 7 {
				// Volume-column portamento also updates the working speed.
				state.effectPorta = r.portaSpeed(state)
			}
		default:
			return fmt.Errorf("unsupported volume-column command %02X", cell.Volume)
		}
	}
	if cell.has(8) {
		if err := r.rowEffect(ctx, state, cell); err != nil {
			return err
		}
	}
	if volumeCommand == volumeVibrato {
		module.Remember(&state.vibrato.depth, volumeParam*4)
	}
	if cell.Mask&0x33 != 0 && state.note >= 120 {
		if instrumentChange && (!cell.has(4) || cell.Volume > 64) {
			defaultSample := state.selected
			if tonePorta && r.module.Flags&32 != 0 && state.sample != 0 {
				defaultSample = state.sample
			}
			if defaultSample != 0 && int(defaultSample) <= len(r.module.Samples) {
				state.volume = int(r.module.Samples[defaultSample-1].Volume)
			}
		}
		resetPorta := r.module.Flags&(4|32) == 4|32 && tonePorta
		canReset := voiceActive && instrumentChange && int(state.selected) <= len(r.module.Instruments)
		if canReset && resetPorta {
			instrument := &r.module.Instruments[state.selected-1]
			state.playingInstrument = state.selected
			r.setVoiceInstrument(state, &state.voice, instrument, state.note, &r.lastCarry)
			state.pendingVariation = true
		}
		switch state.note {
		case 254:
			state.hasPitch, state.hasTarget = false, false
			return r.voiceAction(ctx, &state.voice, noteCut)
		case 255:
			if err := r.voiceAction(ctx, &state.voice, noteRelease); err != nil {
				return err
			}
			if canReset && !tonePorta && r.module.Flags&(4|16) == 4|16 {
				instrument := &r.module.Instruments[state.selected-1]
				if !state.explicitPan {
					var defaults *Sample
					if int(state.selected) <= len(r.module.Samples) {
						defaults = &r.module.Samples[state.selected-1]
					}
					state.resetNotePan(instrument, defaults)
				}
				// The old sample and its gain remain in the voice.
				volume := state.voice.instrumentVolume
				r.setVoiceInstrument(state, &state.voice, instrument, state.note, &r.lastCarry)
				if !skipVariation {
					r.applyInstrumentVariation(state, &state.voice)
				}
				state.voice.instrumentVolume = volume
				if r.options.ImpulseTrackerWAV {
					state.voice.outputFilter = synth.PCMFilter{Cutoff: 127, Envelope: 255}
					return ctx.Emit(state.voice.id, synth.VoiceEvent{Frame: ctx.Frame(), Control: synth.PCMTrackerResetMix{}})
				}
			}
			return nil
		default:
			if r.module.Flags&4 != 0 {
				return r.voiceAction(ctx, &state.voice, noteFade)
			}
		}
	}
	pan := state.pan * float64(r.module.Separation) / 128
	if r.module.Flags&1 == 0 {
		pan = 0
	}
	portamentoNote := noteOn || r.module.Flags&4 != 0 && state.note < 120
	if portamentoNote && tonePorta && voiceActive && state.hasPitch {
		if instrumentChange && sampleNumber != 0 && (sample == nil || sample.PCM.Frames() == 0) {
			// A portamento to an empty sample slot stops the cursor at once.
			state.hasPitch, state.hasTarget = false, false
			id := state.voice.id
			state.voice.id = 0
			return ctx.Emit(id, synth.CutAt(ctx.Frame()))
		}
		if instrumentChange && sample != nil && sample.PCM.Frames() != 0 {
			playingSample := state.sample
			if instrument != nil && !state.explicitPan &&
				(sampleNumber != playingSample || r.module.Flags&32 != 0 || state.voice.instrument != instrument) {
				state.resetNotePan(instrument, sample)
			}
			if sampleNumber != playingSample {
				state.activeRate, state.sample = sample.C5Speed, sampleNumber
				state.sampleVolume = sample.GlobalVolume
				if instrument != nil {
					state.playingInstrument = state.selected
				}
				if err := r.trigger(ctx, index, synth.Trigger{
					Pitch: synth.Pitch{Kind: synth.PitchSampleStep, Value: r.sourceRate(state.period) / float64(ctx.RateHz())},
					Gain:  r.gain(index),
				}, instrument, sampleNumber, state.note, pan, true, false); err != nil {
					return err
				}
			} else if instrument != nil && (r.module.Flags&32 != 0 || state.voice.instrument != instrument) {
				state.playingInstrument = state.selected
				r.setVoiceInstrument(state, &state.voice, instrument, state.note, &r.lastCarry)
				state.pendingVariation = true
			}
		}
		state.target = r.notePeriod(mappedNote, state.activeRate)
		state.hasTarget = state.target != state.period
	} else if noteOn {
		if sample == nil || sample.PCM.Frames() == 0 {
			state.hasPitch, state.hasTarget = false, false
			return r.trigger(ctx, index, synth.Trigger{}, instrument, sampleNumber, state.note, pan, false, skipVariation)
		}
		state.activeRate = sample.C5Speed
		state.period = r.notePeriod(mappedNote, sample.C5Speed)
		state.hasPitch, state.hasTarget = true, false
		if cell.has(8) {
			r.finePitch(state, cell.Command)
		}
		state.sample = sampleNumber
		if instrument != nil {
			state.playingInstrument = state.selected
		}
		var offset int64
		if cell.has(8) && cell.Command == 15 {
			if start, ok := r.sampleOffset(state, sample, false); ok {
				offset = start
			}
		}
		return r.trigger(ctx, index, synth.Trigger{
			Pitch: synth.Pitch{Kind: synth.PitchSampleStep, Value: r.sourceRate(state.period) / float64(ctx.RateHz())},
			Gain:  r.gain(index), OffsetSourceFrame: offset,
		}, instrument, sampleNumber, state.note, pan, false, skipVariation)
	}
	if cell.has(8) {
		r.finePitch(state, cell.Command)
		if cell.Command == 15 && cell.Mask&0x33 != 0 && state.note < 120 && voiceActive && state.sample != 0 {
			active := &r.module.Samples[state.sample-1]
			if offset, ok := r.sampleOffset(state, active, state.voice.released); ok {
				return ctx.Emit(state.voice.id, synth.RetriggerAt(ctx.Frame(), offset, false))
			}
		}
	}
	return nil
}

func (r *Replay[T]) sampleOffset(state *channelState, sample *Sample, released bool) (int64, bool) {
	end := int64(sample.PCM.Frames())
	if sample.Flags&32 != 0 && !released {
		end = sample.SustainEnd
	} else if sample.Flags&16 != 0 {
		end = sample.LoopEnd
	}
	offset := int64(state.highOffset)*65536 + int64(state.offset)*256
	if offset < end {
		return offset, true
	}
	if r.module.Flags&16 != 0 && end > 0 {
		return end - 1, true
	}
	return 0, false
}

func (r *Replay[T]) rememberPitch(state *channelState, command, param uint8) {
	if command == 7 && r.module.Flags&32 != 0 {
		module.Remember(&state.porta, param)
	} else {
		module.Remember(&state.pitch, param)
	}
}

const (
	volumeFineUp = 27 + iota
	volumeFineDown
	volumeVibrato
)

func (c Cell) volumeEffect() (command, param uint8) {
	if !c.has(4) {
		return 0, 0
	}
	switch v := c.Volume; {
	case v >= 65 && v <= 74:
		return volumeFineUp, v - 65
	case v >= 75 && v <= 84:
		return volumeFineDown, v - 75
	case v >= 85 && v <= 94:
		return 4, v - 85
	case v >= 95 && v <= 104:
		return 4, v - 95
	case v >= 105 && v <= 114:
		return 5, (v - 105) * 4
	case v >= 115 && v <= 124:
		return 6, (v - 115) * 4
	case v >= 203 && v <= 212:
		return volumeVibrato, v - 203
	case v >= 193 && v <= 202:
		speeds := [10]uint8{0, 1, 4, 8, 16, 32, 64, 96, 128, 255}
		return 7, speeds[v-193]
	default:
		return 0, 0
	}
}

func (r *Replay[T]) slide(ctx *sequencer.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	column, _ := cell.volumeEffect()
	if cell.has(8) && cell.Command == 19 {
		if r.effectTick(ctx.Tick()) == max(1, int(state.rowSpecial&15)) {
			switch state.rowSpecial >> 4 {
			case 0xc:
				if column != 7 || ctx.Tick() >= r.speed+r.row.extra {
					state.hasPitch, state.hasTarget = false, false
					return r.voiceAction(ctx, &state.voice, noteCut)
				}
			case 0xd:
				state.delayedNoteActive = true
				cell.Mask &^= 0x88
				return r.playCell(ctx, index, cell)
			}
		}
		if state.rowSpecial>>4 == 0xd && !state.delayedNoteActive {
			return nil
		}
	}
	switch column {
	case 4:
		delta := int(state.columnVolume)
		if cell.Volume >= 95 {
			delta = -delta
		}
		state.volume = max(0, min(64, state.volume+delta))
	case 5:
		if state.hasPitch {
			r.shiftPitch(state, float64(state.pitch)*4)
		}
	case 6:
		if state.hasPitch {
			r.shiftPitch(state, -float64(state.pitch)*4)
		}
	case 7:
		r.slidePorta(state, r.portaSpeed(state))
	}
	if cell.has(8) {
		r.tickEffect(state, cell.Command)
	}

	return nil
}

func (r *Replay[T]) slidePitch(state *channelState, command uint8) {
	if !state.hasPitch {
		return
	}
	switch command {
	case 5:
		if state.pitch >= 0xe0 {
			return
		}
		r.shiftPitch(state, float64(state.pitch)*4)
	case 6:
		if state.pitch >= 0xe0 {
			return
		}
		r.shiftPitch(state, -float64(state.pitch)*4)
	}
}

func (r *Replay[T]) portaSpeed(state *channelState) uint8 {
	if r.module.Flags&32 != 0 {
		return state.porta
	}
	return state.pitch
}

func (r *Replay[T]) slidePorta(state *channelState, speed uint8) {
	if !state.hasPitch || !state.hasTarget || speed == 0 {
		return
	}
	amount := float64(speed) * 4
	step := module.ApproachPeriod(state.period, state.target, amount)
	if step == state.target {
		state.period, state.hasTarget = step, false
	} else {
		// Preserve the complete integer step for the native slide table.
		r.shiftPitch(state, math.Copysign(amount, state.target-state.period))
	}
}

const periodClock = 1712 * 8363

func (r *Replay[T]) notePeriod(note uint8, sourceRate int64) float64 {
	semitones := float64(int(note) - 60)
	multiplier := math.Exp2(semitones / 12)
	frequency := float64(sourceRate) * multiplier
	if r.options.ImpulseTrackerWAV {
		frequency = float64(uint64(sourceRate) * uint64(math.Round(multiplier*65536)) >> 16)
	}
	return r.periodForFrequency(max(1, frequency))
}

func (r *Replay[T]) periodForFrequency(frequency float64) float64 {
	if r.module.Flags&8 != 0 {
		return 4608 - 768*math.Log2(frequency/8363)
	}
	return periodClock / frequency
}

func (r *Replay[T]) shiftPitch(state *channelState, amount float64) {
	next := state.period + amount
	// In linear mode, fast notes can have a zero or negative period.
	if r.module.Flags&8 == 0 {
		next = max(1, next)
	}
	if r.options.ImpulseTrackerWAV {
		frequency := r.sourceRate(next)
		if r.module.Flags&8 != 0 {
			frequency = r.linearModulation(r.sourceRate(state.period), -amount)
		} else {
			frequency = math.Trunc(frequency)
		}
		next = r.periodForFrequency(max(1, frequency))
	}
	state.period = next
}

func (r *Replay[T]) sourceRate(period float64) float64 {
	if r.module.Flags&8 != 0 {
		return 8363 * math.Exp2((4608-period)/768)
	}
	return periodClock / period
}

func (r *Replay[T]) gain(index int) float64 {
	return r.gainAtVolume(index, r.channels[index].volume)
}

func (r *Replay[T]) gainAtVolume(index, volume int) float64 {
	return r.voiceGain(index, volume) * float64(r.globalVolume)
}

func (r *Replay[T]) voiceGain(index, volume int) float64 {
	state := &r.channels[index]
	gain := float64(volume) * float64(state.sampleVolume) * float64(state.channelVolume) / (64 * 64 * 64 * 128)
	if r.options.ImpulseTrackerWAV {
		gain *= float64(min(r.module.MixVolume, 128)) / 128
	}
	if state.playingInstrument != 0 {
		gain *= float64(min(r.module.Instruments[state.playingInstrument-1].GlobalVolume, 128)) / 128
	}
	return gain
}

func (r *Replay[T]) resolveNote(selected, note uint8) (sample, transposed uint8, instrument *Instrument) {
	if r.module.Flags&4 == 0 {
		return selected, note, nil
	}
	if selected == 0 || int(selected) > len(r.module.Instruments) || note >= 120 {
		return 0, note, nil
	}
	instrument = &r.module.Instruments[selected-1]
	key := instrument.Keys[note]
	return key.Sample, key.Note, instrument
}

func (r *Replay[T]) muted(channel int) bool {
	return channel < headerChannels && r.module.ChannelPan[channel]&128 != 0
}

func (state *channelState) setPan(pan float64, surround bool) {
	state.explicitPan = true
	state.pan, state.hostPan, state.panMotion = pan, pan, 0
	state.surround, state.hostSurround = surround, surround
}

func (state *channelState) resetNotePan(instrument *Instrument, sample *Sample) {
	state.pan, state.surround, state.panMotion = state.hostPan, state.hostSurround, 0
	if instrument != nil && instrument.Pan&128 == 0 {
		state.pan, state.surround = float64(min(instrument.Pan, 64))/32-1, false
	}
	if sample != nil && sample.Pan&128 != 0 {
		pan := float64(sample.Pan&127)/32 - 1
		state.pan, state.surround = pan, false
		if instrument == nil {
			state.hostPan, state.hostSurround = pan, false
		}
	}
}

func (r *Replay[T]) effectTick(tick int) int {
	return tick % (r.speed + r.row.extra)
}
