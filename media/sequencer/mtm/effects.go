package mtm

import (
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

func (r *Replay[T]) playRow(ctx *sequencer.TickContext, ch sequencer.ChannelID, state *channelState, cell Cell) error {
	extended := cell.Effect == 14
	sub, value := cell.Param>>4, cell.Param&15
	delay := r.gus != nil && extended && sub == 13 && value != 0
	hasInstrument := cell.Sample > 0 && int(cell.Sample) <= len(r.song.Samples)
	changedInstrument := hasInstrument && cell.Sample != state.sample
	hadPeriod := r.hasPitch(state)
	portamento := cell.Effect == 3 || cell.Effect == 5
	if r.gus != nil {
		state.native.enterRow(cell.Effect, cell.Note != 0)
		r.selectSample(state, cell.Sample)
		if cell.Effect != 7 {
			state.tremoloPhase = 0
		} else if !state.nativeTremoloActive || hasInstrument {
			state.nativeTremoloCenter = state.volume
		}
		state.nativeTremoloActive = cell.Effect == 7
	} else {
		r.selectOpenMPTSample(state, cell, hasInstrument, portamento && hadPeriod)
		if state.lastArpeggioPeriod != 0 && (cell.Effect == 1 || cell.Effect == 2) {
			state.period = state.lastArpeggioPeriod
		}
		state.lastArpeggioPeriod = 0
		state.rememberOpenMPTVolumeSlide(cell)
		if cell.Effect == 5 || cell.Effect == 6 || cell.Effect == 10 {
			state.advanceOpenMPTVolumeSlide(true)
		}
	}

	offset := int64(0)
	switch cell.Effect {
	case 3:
		if cell.Param != 0 {
			state.porta = int(cell.Param)
		}
	case 4:
		rememberModulation(&state.vibrato, cell.Param)
	case 7:
		rememberModulation(&state.tremolo, cell.Param)
	case 9:
		if r.gus != nil {
			offset = 256 * int64(cell.Param)
		} else {
			module.Remember(&state.sampleOffset, cell.Param)
			offset = 256 * int64(state.sampleOffset)
		}
	case 11:
		if int(cell.Param) >= len(r.song.Orders) {
			ctx.EndSong()
		} else if err := ctx.JumpOrder(int(cell.Param)); err != nil {
			return err
		}
	case 12:
		state.volume = min(int(cell.Param), 64)
	case 13:
		row := module.DecimalRow(cell.Param)
		if row >= r.song.Rows {
			row = 0
		}
		if err := ctx.BreakPattern(row); err != nil {
			return err
		}
	case 14:
		switch sub {
		case 5:
			if r.gus == nil {
				// OpenMPT applies E5x when a note uses a sample, including
				// when the note uses the channel's previously selected sample.
				if cell.Note != 0 && state.sample != 0 {
					state.finetune = int8(value)
					r.sampleFinetune[state.sample-1] = state.finetune
				}
			} else if hasInstrument {
				// The editor changes the instrument's tuning for subsequent notes on any channel.
				r.sampleFinetune[cell.Sample-1] = int8(value)
			}
		case 8:
			state.pan = value
			state.softwarePan = (uint16(value)*256 + 8) / 15
		case 10:
			state.volume = min(state.volume+int(value), 64)
		case 11:
			state.volume = max(state.volume-int(value), 0)
		case 12:
			if value == 0 {
				state.volume = 0
			}
		case 14:
			repeats := int(value)
			if r.gus != nil {
				// The native delay counts the command row among its cycles.
				repeats = max(0, repeats-1)
			}
			if err := ctx.RepeatRow(repeats); err != nil {
				return err
			}
		}
	case 15:
		if err := r.changeTiming(ctx, cell.Param); err != nil {
			return err
		}
	}
	if r.gus != nil && portamento {
		// A portamento note sets the destination without replacing the
		// current rate. A different instrument can restart an already
		// pitched voice, using that current rate at the restart.
		if cell.Note != 0 {
			state.native.target = renaissanceNoteRate(cell.Note, r.finetuneForSample(state.sample))
			if changedInstrument && hadPeriod {
				return r.trigger(ctx, ch, state, 0)
			}
		}
		r.gus.channels[ch].step = renaissancePitchStep(state.native.rate)
		return nil
	}

	if cell.Note != 0 && !delay {
		if portamento && hadPeriod {
			state.target = notePeriod(cell.Note, state.finetune)
		} else {
			r.setNote(state, cell.Note)
			if r.gus == nil && cell.Effect == 0 && cell.Param != 0 {
				state.lastArpeggioPeriod = state.period
			}
			if extended {
				r.fineSlide(state, sub, cell.Param)
			}
			return r.trigger(ctx, ch, state, offset)
		}
	}
	if extended {
		r.fineSlide(state, sub, cell.Param)
		if sub == 8 && r.gus == nil {
			pan, _ := softwareBalance(state.softwarePan)
			if err := module.Emit(ctx, ch, synth.SetPanAt(ctx.Frame(), pan)); err != nil {
				return err
			}
		}
	}
	if r.gus != nil {
		if (cell.Note == 0 || delay) && hasInstrument {
			return r.trigger(ctx, ch, state, offset)
		}
		r.gus.channels[ch].step = renaissancePitchStep(state.native.rate)
		return nil
	}
	if cell.Effect == 9 && cell.Note == 0 && state.sample != 0 {
		sample := r.song.Samples[state.sample-1]
		offset = sample.openMPTOffset(offset)
		if offset < int64(sample.PCM.Frames()) {
			if err := module.Emit(ctx, ch, synth.RetriggerAt(ctx.Frame(), offset, false)); err != nil {
				return err
			}
		}
	}
	period := state.period
	if cell.Effect == 0 && cell.Param != 0 && state.note != 0 {
		period = state.openMPTArpeggioPeriod(cell.Param, 0)
	} else if cell.Effect == 4 || cell.Effect == 6 {
		period = state.openMPTVibrato(false)
	}
	return r.applyVoice(ctx, ch, state, period, state.volume)
}

func (r *Replay[T]) changeTiming(ctx *sequencer.TickContext, value uint8) error {
	if value == 0 {
		return nil
	}
	if r.gus != nil {
		r.clock.pending = timerReload(value)
		return nil
	}
	if value < 32 {
		if err := ctx.SetSpeed(int(value)); err != nil {
			return err
		}
		if r.independentTiming {
			return nil
		}
		return setOpenMPTTempo(ctx, 125)
	}
	if !r.independentTiming {
		if err := ctx.SetSpeed(6); err != nil {
			return err
		}
	}
	return setOpenMPTTempo(ctx, value)
}

func setOpenMPTTempo(ctx *sequencer.TickContext, bpm uint8) error {
	// The classic OpenMPT clock discards partial frames on each tick.
	return ctx.SetTickFrames(5 * int64(ctx.RateHz()) / (2 * int64(bpm)))
}

func (r *Replay[T]) selectSample(state *channelState, sample uint8) {
	if sample == 0 || int(sample) > len(r.song.Samples) {
		return
	}
	s := r.song.Samples[sample-1]
	state.sample, state.volume, state.finetune = sample, min(int(s.Volume), 64), r.sampleFinetune[sample-1]
}

func (r *Replay[T]) selectOpenMPTSample(state *channelState, cell Cell, hasInstrument, portamento bool) {
	if hasInstrument {
		state.volume = min(int(r.song.Samples[cell.Sample-1].Volume), 64)
		state.pendingSample = cell.Sample
	}
	if cell.Note == 0 {
		return
	}
	if !portamento && state.pendingSample != 0 {
		state.sample = state.pendingSample
		state.finetune = r.finetuneForSample(state.sample)
	}
	state.pendingSample = 0
}

func (r *Replay[T]) setNote(s *channelState, note uint8) {
	if r.gus != nil {
		s.native.start(note, r.finetuneForSample(s.sample))
		return
	}
	s.note = note
	s.period = notePeriod(note, s.finetune)
	s.target = 0
	s.vibratoPhase, s.tremoloPhase = 0, 0
}

func (r *Replay[T]) finetuneForSample(sample uint8) int8 {
	if sample == 0 {
		return 0
	}
	return r.sampleFinetune[sample-1]
}

func (r *Replay[T]) fineSlide(s *channelState, command, param uint8) {
	if r.gus != nil {
		// The Renaissance editor applies the full E1x/E2x parameter.
		switch command {
		case 1:
			s.native.rate = slideRenaissanceRate(s.native.rate, int(param)<<8)
		case 2:
			s.native.rate = slideRenaissanceRate(s.native.rate, -int(param)<<8)
		}
		return
	}
	if s.period == 0 {
		return
	}
	value := param & 15
	switch command {
	case 1:
		s.period = max(s.period-periodScale*int(value), minPeriod)
	case 2:
		s.period = min(s.period+periodScale*int(value), maxPeriod)
	}
}

func rememberModulation(memory *uint8, param uint8) {
	if param&0xf0 != 0 {
		*memory = *memory&15 | param&0xf0
	}
	if param&15 != 0 {
		*memory = *memory&0xf0 | param&15
	}
}

var sine = [...]int{
	0, 24, 49, 74, 97, 120, 141, 161, 180, 197, 212, 224, 235, 244, 250, 253,
	255, 253, 250, 244, 235, 224, 212, 197, 180, 161, 141, 120, 97, 74, 49, 24,
}

func modulation(phase *uint8, memory uint8, scale int) int {
	index := *phase >> 2
	delta := sine[index&31] * int(memory&15) >> scale
	*phase += (memory >> 4) << 2
	if index >= 32 {
		return -delta
	}
	return delta
}

func (r *Replay[T]) advanceEffects(ctx *sequencer.TickContext, ch sequencer.ChannelID, state *channelState, cell Cell) error {
	tick := ctx.Tick()
	if tick == 0 {
		return nil
	}
	if cell.Effect == 14 {
		value := int(cell.Param & 15)
		command := cell.Param >> 4
		if r.gus == nil && command == 13 {
			// OpenMPT starts a note beside EDx immediately, then retriggers it.
			command = 9
		}
		switch command {
		case 9:
			if value > 0 && tick == value && (r.gus != nil || ctx.RowRepeat() == 0) {
				if r.gus == nil {
					state.pendingSample = 0
				}
				return r.trigger(ctx, ch, state, 0)
			}
		case 12:
			if tick == value {
				state.volume = 0
			}
		case 13:
			if tick == value && ctx.RowRepeat() == 0 {
				// Renaissance starts with the old frequency and writes the
				// newly calculated pitch at the next effect tick.
				step := r.gus.channels[ch].step
				note := cell.Note
				if note == 0 {
					note = state.native.note
				}
				if note != 0 {
					r.setNote(state, note)
				}
				err := r.trigger(ctx, ch, state, 0)
				r.gus.channels[ch].step = step
				return err
			}
		}
	}
	if !r.hasPitch(state) {
		return nil
	}
	if r.gus != nil {
		state.native.advance(cell, tick, state.porta, state.vibrato)
	}
	volume := state.volume
	switch cell.Effect {
	case 5:
		// The original 5xy command stops changing volume on the tick
		// that reaches its portamento target.
		if r.gus != nil && state.native.rate == state.native.target {
			break
		}
		fallthrough
	case 6, 10:
		if r.gus != nil {
			state.volume = module.SlideVolume(state.volume, cell.Param)
		} else {
			state.advanceOpenMPTVolumeSlide(false)
		}
		volume = state.volume
	case 7:
		if r.gus != nil {
			delta := renaissanceModulation(&state.tremoloPhase, state.tremolo) >> 8
			state.volume = min(max(state.nativeTremoloCenter+delta, 0), 64)
			volume = state.volume
		} else {
			volume = min(max(state.volume+modulation(&state.tremoloPhase, state.tremolo, 6), 0), 64)
		}
	}
	if r.gus != nil {
		r.gus.update(ch, state.native.rate, volume, state.pan)
		return nil
	}

	switch cell.Effect {
	case 1:
		state.period = max(state.period-periodScale*int(cell.Param), minPeriod)
	case 2:
		state.period = min(state.period+periodScale*int(cell.Param), maxPeriod)
	case 3, 5:
		if state.target > 0 {
			state.period = module.Approach(state.period, state.target, periodScale*state.porta)
		}
	}
	period := state.period
	switch cell.Effect {
	case 0:
		if cell.Param != 0 && state.note != 0 {
			period = state.openMPTArpeggioPeriod(cell.Param, tick)
		}
	case 4, 6:
		period = state.openMPTVibrato(true)
	}
	return r.applyVoice(ctx, ch, state, period, volume)
}

func (s *channelState) openMPTArpeggioPeriod(param uint8, tick int) int {
	note := s.note
	switch tick % 3 {
	case 1:
		note += param >> 4
	case 2:
		note += param & 15
	}
	s.lastArpeggioPeriod = notePeriod(note, s.finetune)
	return s.lastArpeggioPeriod
}

func (s *channelState) rememberOpenMPTVolumeSlide(cell Cell) {
	param := cell.Param
	switch cell.Effect {
	case 8:
		return // The MTM loader ignores 8xx.
	case 10:
		if param>>4 != 0 {
			param &= 0xf0
		}
	case 14:
		switch param >> 4 {
		case 0, 3, 4, 6, 7, 15:
			return // Reserved MTM commands have no effect memory.
		}
	}
	module.Remember(&s.volumeMemory, param)
}

func (s *channelState) advanceOpenMPTVolumeSlide(firstTick bool) {
	up, down := int(s.volumeMemory>>4), int(s.volumeMemory&15)
	switch {
	case down == 15 && up != 0:
		if firstTick {
			s.volume = min(s.volume+up, 64)
		}
	case up == 15 && down != 0:
		if firstTick {
			s.volume = max(s.volume-down, 0)
		}
	case down != 0:
		if !firstTick || down == 15 {
			s.volume = max(s.volume-down, 0)
		}
	default:
		if !firstTick || up == 15 {
			s.volume = min(s.volume+up, 64)
		}
	}
}

func (r *Replay[T]) applyVoice(ctx *sequencer.TickContext, ch sequencer.ChannelID, state *channelState, period, volume int) error {
	if period == 0 {
		return nil
	}
	if err := module.SetSourceRate(ctx, ch, sourceHz(period)); err != nil {
		return err
	}
	_, gain := softwareBalance(state.softwarePan)
	return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), gain*float64(volume)/64))
}
