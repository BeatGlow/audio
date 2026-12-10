package mod

import (
	"fmt"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

func (r *pcReplay) row(ctx *sequencer.TickContext, ch sequencer.ChannelID, s *pcChannel, cell Cell, flow *rowCommands) error {
	extended, value := cell.Param>>4, cell.Param&15
	if cell.Effect == 0xe && extended == 0xd && value != 0 {
		return s.update(ctx, ch, s.period, s.volume)
	}
	portamento := pcPortamento(cell.Effect) && s.period != 0
	if err := r.note(s, cell); err != nil {
		return err
	}
	var offset int64
	switch cell.Effect {
	case 3:
		if cell.Param != 0 {
			s.porta = pcPeriodUnit * int(cell.Param)
		}
	case 4:
		s.vibrato.remember(cell.Param)
	case 5, 6, 0xa:
		module.Remember(&s.volumeSlide, cell.Param)
	case 7:
		s.tremolo.remember(cell.Param)
	case 8:
		r.setPan(s, cell.Param)
	case 9:
		module.Remember(&s.offset, cell.Param)
		offset = 256 * int64(s.offset)
	case 0xb:
		flow.jump, flow.order, flow.row = true, int(cell.Param), 0
	case 0xc:
		s.volume = min(int(cell.Param), 64)
	case 0xd:
		flow.breakPattern, flow.row = true, module.DecimalRow(cell.Param)
		if flow.row >= rows {
			flow.row = 0
		}
	case 0xe:
		r.extendedRow(ctx, s, extended, value, flow)
	case 0xf:
		switch {
		case cell.Param >= 32:
			r.bpm = cell.Param
		case cell.Param > 0:
			r.speed = cell.Param
			if err := ctx.SetSpeed(int(r.speed)); err != nil {
				return err
			}
		}
	}
	if cell.Period != 0 && !portamento {
		return r.trigger(ctx, ch, s, offset)
	}
	if cell.Effect == 9 && cell.Period == 0 {
		return r.trigger(ctx, ch, s, offset)
	}
	if cell.Effect == 0xe && extended == 9 && cell.Period == 0 && value != 0 {
		return r.trigger(ctx, ch, s, 0)
	}
	return s.update(ctx, ch, s.modulatedPeriod(cell.Effect, false), s.volume)
}

func (r *pcReplay) note(s *pcChannel, cell Cell) error {
	if cell.Sample > slots {
		return fmt.Errorf("invalid sample %d", cell.Sample)
	}
	if cell.Sample != 0 {
		s.pending = cell.Sample
		s.volume = min(int(r.song.Samples[cell.Sample-1].Volume), 64)
	}
	if cell.Period == 0 {
		return nil
	}
	s.note = pcNote(int(cell.Period)*pcPeriodUnit, 0)
	if pcPortamento(cell.Effect) && s.period != 0 {
		s.target = pcPeriod(s.note, s.fineTune)
		return nil
	}
	if s.pending != 0 {
		s.sample, s.pending = s.pending, 0
		s.fineTune = r.song.Samples[s.sample-1].FineTune
	}
	if cell.Effect == 0xe && cell.Param>>4 == 5 {
		s.fineTune = int8(cell.Param<<4) >> 4
	}
	s.period, s.target = pcPeriod(s.note, s.fineTune), 0
	s.vibrato.reset()
	s.tremolo.reset()
	return nil
}

func pcPortamento(effect uint8) bool { return effect == 3 || effect == 5 }

func (r *pcReplay) setPan(s *pcChannel, param uint8) {
	s.surround = r.pan7Bit && param == 0xa4
	s.pan = int(param)
	if s.surround {
		s.pan = 128
	} else if r.pan7Bit {
		s.pan = min(256, s.pan*2)
	}
}

func (r *pcReplay) extendedRow(ctx *sequencer.TickContext, s *pcChannel, command, value uint8, flow *rowCommands) {
	switch command {
	case 1:
		s.slide(-pcPeriodUnit * int(value))
	case 2:
		s.slide(pcPeriodUnit * int(value))
	case 3:
		s.glissando = value != 0
	case 4:
		s.vibrato.waveform = value
	case 6:
		if value == 0 {
			s.loopRow = ctx.Position().Row
			return
		}
		if s.loopCount == 0 {
			s.loopCount = int(value)
		} else {
			s.loopCount--
		}
		if s.loopCount > 0 {
			flow.loop, flow.row = true, s.loopRow
		}
	case 7:
		s.tremolo.waveform = value
	case 8:
		s.pan, s.surround = (256*int(value)+7)/15, false
	case 0xa:
		s.volume = min(s.volume+int(value), 64)
	case 0xb:
		s.volume = max(s.volume-int(value), 0)
	case 0xc:
		if value == 0 {
			s.volume = 0
		}
	case 0xe:
		flow.delay = int(value)
	}
}

func (s *pcChannel) slide(delta int) {
	if s.period != 0 {
		s.period = min(max(s.period+delta, pcMinPeriod), pcMaxPeriod)
	}
}

func (r *pcReplay) effects(ctx *sequencer.TickContext, ch sequencer.ChannelID, s *pcChannel, cell Cell) error {
	period, volume := s.period, s.volume
	tick := ctx.Tick()
	switch cell.Effect {
	case 0:
		if period != 0 && cell.Param != 0 {
			note := pcNote(period, s.fineTune)
			switch tick % 3 {
			case 1:
				note += int(cell.Param >> 4)
			case 2:
				note += int(cell.Param & 15)
			}
			period = pcPeriod(note, s.fineTune)
		}
	case 1, 2:
		if tick != 0 {
			delta := pcPeriodUnit * int(cell.Param)
			if cell.Effect == 1 {
				delta = -delta
			}
			s.slide(delta)
			period = s.period
		}
	case 3, 5:
		if tick != 0 && s.target != 0 {
			s.period = module.Approach(s.period, s.target, s.porta)
			period = s.period
			if s.glissando {
				period = pcPeriod(pcNote(period, s.fineTune), s.fineTune)
			}
		}
	case 4, 6:
		period = s.modulatedPeriod(cell.Effect, tick != 0)
	case 7:
		if tick != 0 {
			volume = min(max(volume+s.tremolo.advance(6, s.tremolo.position), 0), 64)
		}
	case 0xe:
		return r.extendedTick(ctx, ch, s, cell)
	}
	if tick != 0 && (cell.Effect == 5 || cell.Effect == 6 || cell.Effect == 0xa) {
		s.volume = module.SlideVolume(s.volume, s.volumeSlide)
		volume = s.volume
	}
	return s.update(ctx, ch, period, volume)
}

func (s *pcChannel) modulatedPeriod(effect uint8, advance bool) int {
	if s.period == 0 || (effect != 4 && effect != 6) {
		return s.period
	}
	vibrato := s.vibrato
	delta := vibrato.advance(5, vibrato.position)
	if advance {
		s.vibrato.position = vibrato.position
	}
	return s.period + delta
}

func (r *pcReplay) extendedTick(ctx *sequencer.TickContext, ch sequencer.ChannelID, s *pcChannel, cell Cell) error {
	command, value := cell.Param>>4, int(cell.Param&15)
	tick := ctx.Tick()
	switch command {
	case 9:
		if value > 0 && tick%value == 0 {
			return r.trigger(ctx, ch, s, 0)
		}
	case 0xc:
		if tick == value {
			s.volume = 0
			return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), 0))
		}
	case 0xd:
		if tick == value && value != 0 && ctx.RowRepeat() == 0 {
			if err := r.note(s, cell); err != nil {
				return err
			}
			if cell.Period != 0 {
				return r.trigger(ctx, ch, s, 0)
			}
		}
	}
	return s.update(ctx, ch, s.period, s.volume)
}
