package mod

import (
	"fmt"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

type channelState struct {
	cell                       Cell
	sample                     uint8
	fineTune                   int8
	volume, period             int
	outputVolume, outputPeriod int
	start, end                 int64
	offsetMemory               uint8
	target, portaSpeed         int
	portaUp, glissando         bool
	vibrato, tremolo           modulation
	loopRow, loopCount         int
	invertSpeed, invertPhase   uint8
	invertFrame                int64
}

// Reset clears channel and timing state before a pass through the song.
func (r *Replay[T]) Reset() error {
	if r.pc != nil {
		r.pc.reset()
		return nil
	}
	clear(r.channels[:])
	r.pendingTempo = 0
	r.speed, r.tempo = 6, 125
	if r.timing == NTSCVBlank {
		r.tempo = 150
	}
	r.next = rowPosition{}
	r.mixer.reset()
	return nil
}

// StepTick processes the row's commands in native channel order.
func (r *Replay[T]) StepTick(ctx *sequencer.TickContext) error {
	if r.pc != nil {
		return r.pc.stepTick(ctx)
	}
	if bpm := r.pendingTempo; bpm != 0 {
		r.pendingTempo = 0
		if err := ctx.SetTickDuration(tickSeconds(bpm)); err != nil {
			return err
		}
		r.tempo = bpm
	}
	pos := ctx.Position()
	newRow := pos.Tick == 0 && ctx.RowRepeat() == 0
	if newRow {
		r.next = rowPosition{order: pos.Order, row: pos.Row}
	}
	pattern := r.module.Orders[pos.Order]
	var flow rowCommands
	for index, cell := range r.module.Patterns[pattern][pos.Row] {
		var err error
		switch {
		case r.dialect == NoiseTracker && newRow:
			err = r.playNoiseRow(ctx, index, cell, &flow)
		case r.dialect == NoiseTracker:
			err = r.playNoiseEffects(ctx, index)
		case newRow:
			err = r.playRow(ctx, index, cell, &flow)
		default:
			err = r.playEffects(ctx, index, &flow)
		}
		if err != nil {
			return fmt.Errorf("MOD pattern %d row %d channel %d: %w", pattern, pos.Row, index, err)
		}
	}
	if pos.Tick == 0 {
		return r.advanceRow(ctx, flow)
	}
	return nil
}

func (r *Replay[T]) playRow(ctx *sequencer.TickContext, index int, cell Cell, flow *rowCommands) error {
	state := &r.channels[index]
	if state.cell.Period == 0 && state.cell.Effect == 0 && state.cell.Param == 0 {
		if err := r.setPeriod(ctx, index, state.period); err != nil {
			return err
		}
	}
	state.cell = cell
	if cell.Sample > slots {
		return fmt.Errorf("invalid sample %d", cell.Sample)
	}
	if cell.Sample != 0 {
		r.selectSample(index, cell.Sample)
	}
	if cell.Effect == 9 {
		if cell.Param != 0 {
			state.offsetMemory = cell.Param
		}
		state.applyOffset()
	}
	if cell.Effect == 0xe && cell.Param>>4 == 5 {
		state.fineTune = int8(cell.Param<<4) >> 4
	}
	retrigger := cell.Effect == 0xe && cell.Param>>4 == 9
	if cell.Sample != 0 && cell.Period == 0 && !retrigger &&
		r.mixer.canRestartEmpty(sequencer.ChannelID(index), cell.Sample) {
		// Once an empty DMA range has taken over, a lone looped instrument
		// starts from its initial range without waiting for another reload.
		if err := r.trigger(ctx, index, false); err != nil {
			return err
		}
	}
	if cell.Period != 0 {
		switch {
		case cell.Effect == 3 || cell.Effect == 5:
			state.target = portamentoTarget(int(cell.Period), state.fineTune)
			state.portaUp = state.period > state.target
			if state.period == state.target {
				state.target = 0
			}
		case cell.Effect == 0xe && cell.Param>>4 == 0xd:
			// Note delay sets the new replayer period now. Paula receives it
			// when the delayed trigger runs.
			state.period = tunedPeriod(int(cell.Period), state.fineTune)
		default:
			state.period = tunedPeriod(int(cell.Period), state.fineTune)
			state.vibrato.reset()
			state.tremolo.reset()
			if err := r.trigger(ctx, index, cell.Effect == 9); err != nil {
				return err
			}
		}
	}
	if err := r.rowEffect(ctx, index, cell, flow); err != nil {
		return err
	}
	return r.setVolume(ctx, index, state.volume)
}

func (r *Replay[T]) selectSample(index int, slot uint8) {
	state := &r.channels[index]
	sample := r.module.Samples[slot-1]
	state.sample, state.fineTune, state.volume = slot, sample.FineTune, int(sample.Volume)
	state.start, state.end = 0, sample.Length
	state.invertFrame = sample.LoopStart
	if sample.LoopStart > 0 && sample.LoopStart+max(sample.LoopLength, 2) <= sample.Length {
		state.end = sample.LoopStart + max(sample.LoopLength, 2)
	}
	r.mixer.selectSample(sequencer.ChannelID(index), slot)
}

func (r *Replay[T]) rowEffect(ctx *sequencer.TickContext, index int, cell Cell, flow *rowCommands) error {
	state := &r.channels[index]
	switch cell.Effect {
	case 0, 1, 2, 3, 4, 5, 6, 7, 8, 0xa:
		// 8xx has no playback effect in ProTracker 2.
		return r.setPeriod(ctx, index, state.period)
	case 9:
		// Offset was applied before the optional note trigger.
	case 0xb:
		flow.jump, flow.breakPattern = true, true
		flow.order, flow.row = int(cell.Param&0x7f), 0
	case 0xc:
		state.volume = min(int(cell.Param), 64)
	case 0xd:
		flow.breakPattern, flow.row = true, module.DecimalRow(cell.Param)
		if flow.row >= rows {
			flow.row = 0
		}
	case 0xe:
		return r.extendedEffect(ctx, index, flow)
	case 0xf:
		switch {
		case cell.Param == 0:
			flow.stop = true
		case cell.Param < 32 || r.timing != PALCIA:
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
	return nil
}

func (r *Replay[T]) playEffects(ctx *sequencer.TickContext, index int, flow *rowCommands) error {
	r.advanceInversion(index)
	state := &r.channels[index]
	effect, param := state.cell.Effect, state.cell.Param
	period, volume := state.outputPeriod, state.volume
	switch effect {
	case 0:
		if param != 0 {
			period = arpeggioPeriod(state.period, state.fineTune, param, ctx.Tick())
		}
	case 1, 2:
		period = state.pitchSlide(int(param), effect == 1)
	case 3, 5:
		if effect == 3 && param != 0 {
			state.portaSpeed = int(param)
		}
		period = state.tonePortamento()
		if effect == 5 {
			state.volume = module.SlideVolume(state.volume, param)
			volume = state.volume
		}
	case 4, 6:
		if effect == 4 {
			state.vibrato.remember(param)
		}
		period = state.period + state.vibrato.advance(7, state.vibrato.position)
		if effect == 6 {
			state.volume = module.SlideVolume(state.volume, param)
			volume = state.volume
		}
	case 7:
		state.tremolo.remember(param)
		period = state.period
		// The historical ramp tremolo tests the vibrato phase for polarity.
		volume = min(max(state.volume+state.tremolo.advance(6, state.vibrato.position), 0), 64)
	case 0xe:
		if err := r.extendedEffect(ctx, index, flow); err != nil {
			return err
		}
		return r.setVolume(ctx, index, state.volume)
	default:
		period = state.period
		if effect == 0xa {
			state.volume = module.SlideVolume(state.volume, param)
			volume = state.volume
		}
	}
	if err := r.setPeriod(ctx, index, period); err != nil {
		return err
	}
	return r.setVolume(ctx, index, volume)
}

func (r *Replay[T]) extendedEffect(ctx *sequencer.TickContext, index int, flow *rowCommands) error {
	state := &r.channels[index]
	tick := ctx.Tick()
	command, param := state.cell.Param>>4, state.cell.Param&15
	switch command {
	case 0:
		if tick == 0 {
			r.mixer.setLEDFilter(param&1 == 0)
		}
	case 1, 2:
		if tick == 0 {
			return r.setPeriod(ctx, index, state.pitchSlide(int(param), command == 1))
		}
	case 3:
		state.glissando = param != 0
	case 4:
		state.vibrato.waveform = param
	case 5:
		state.fineTune = int8(param<<4) >> 4
	case 6:
		if tick == 0 {
			r.patternLoop(state, int(param), flow)
		}
	case 7:
		state.tremolo.waveform = param
	case 8:
		// E8x is a sync marker with the historical sample effect disabled.
	case 9:
		if param != 0 && tick%int(param) == 0 && (tick != 0 || state.cell.Period == 0) {
			return r.trigger(ctx, index, false)
		}
	case 0xa:
		if tick == 0 {
			state.volume = min(state.volume+int(param), 64)
		}
	case 0xb:
		if tick == 0 {
			state.volume = max(state.volume-int(param), 0)
		}
	case 0xc:
		if tick == int(param) {
			// Paula keeps reading the sample. A subsequent volume change can
			// make the same playback position audible again.
			state.volume = 0
		}
	case 0xd:
		if tick == int(param) && state.cell.Period != 0 {
			return r.trigger(ctx, index, false)
		}
	case 0xe:
		if tick == 0 && ctx.RowRepeat() == 0 {
			flow.delay = int(param)
		}
	case 0xf:
		if tick == 0 {
			state.invertSpeed = param
			r.advanceInversion(index)
		}
	}
	return nil
}

// The EFx rate table is from the ProTracker 2 Amiga replayer.
var invertRates = [...]uint8{0, 5, 6, 7, 8, 10, 11, 13, 16, 19, 22, 26, 32, 43, 64, 128}

func (r *Replay[T]) advanceInversion(index int) {
	state := &r.channels[index]
	if state.invertSpeed == 0 {
		return
	}
	state.invertPhase += invertRates[state.invertSpeed]
	if state.invertPhase < 128 {
		return
	}
	state.invertPhase = 0
	if state.sample == 0 {
		return
	}
	sample := r.module.Samples[state.sample-1]
	end := sample.LoopStart + max(sample.LoopLength, 2)
	if sample.LoopStart < 0 || end > int64(sample.PCM.Frames()) {
		return
	}
	state.invertFrame++
	if state.invertFrame >= end {
		state.invertFrame = sample.LoopStart
	}
	r.mixer.invertLoopByte(state.sample, state.invertFrame)
}

func (s *channelState) pitchSlide(delta int, up bool) int {
	if up {
		s.period = (s.period - delta) & 0xffff
		if s.period&0xfff < 113 {
			s.period = s.period&0xf000 | 113
		}
	} else {
		s.period = (s.period + delta) & 0xffff
		if s.period&0xfff > 856 {
			s.period = s.period&0xf000 | 856
		}
	}
	return s.period & 0xfff
}

func (s *channelState) tonePortamento() int {
	if s.target == 0 {
		return s.outputPeriod
	}
	if s.portaUp {
		s.period = max(s.period-s.portaSpeed, s.target)
	} else {
		s.period = min(s.period+s.portaSpeed, s.target)
	}
	if s.period == s.target {
		s.target = 0
	}
	if s.glissando {
		table := &periods[s.fineTune&15]
		if note := periodIndex(table, s.period); note < len(table) {
			return table[note]
		}
		return 0
	}
	return s.period
}

func (s *channelState) applyOffset() {
	offset := 256 * int64(s.offsetMemory)
	if offset < s.end-s.start {
		s.start += offset
	} else {
		s.end = min(s.end, s.start+2)
	}
}

func (r *Replay[T]) trigger(ctx *sequencer.TickContext, index int, offsetCommand bool) error {
	state := &r.channels[index]
	state.outputPeriod, state.outputVolume = state.period, state.volume
	start, end := state.start, state.end
	if offsetCommand {
		// Paula already latched the first start and length. ProTracker
		// applies the second 9xx to the registers for subsequent triggers.
		state.applyOffset()
	}
	return r.mixer.trigger(ctx, sequencer.ChannelID(index), state.sample,
		dmaPeriod(state.period), state.volume, start, end)
}

func (r *Replay[T]) setPeriod(ctx *sequencer.TickContext, index, period int) error {
	state := &r.channels[index]
	period &= 0xffff
	if period == state.outputPeriod {
		return nil
	}
	state.outputPeriod = period
	return module.SetSourceRate(ctx, sequencer.ChannelID(index), r.timing.paulaClock()/float64(dmaPeriod(period)))
}

func dmaPeriod(period int) int {
	if period == 0 {
		// Paula's zero period reloads as a full 16-bit counter cycle.
		return 1 << 16
	}
	return period
}

func (r *Replay[T]) setVolume(ctx *sequencer.TickContext, index, volume int) error {
	state := &r.channels[index]
	if volume == state.outputVolume {
		return nil
	}
	state.outputVolume = volume
	return module.Emit(ctx, sequencer.ChannelID(index), synth.SetGainAt(ctx.Frame(), float64(volume)/64))
}
