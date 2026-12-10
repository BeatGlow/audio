package s3m

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

func (r *Replay[T]) rowEffect(ctx *sequencer.TickContext, state *channelState, cell Cell) error {
	state.commandParam = cell.Param
	module.Remember(&state.effect, cell.Param)
	switch cell.Command {
	case 0:
	case 1:
		if cell.Param != 0 {
			return ctx.SetSpeed(int(cell.Param))
		}
	case 2:
		order, ok := module.ResolveOrder(r.orders, int(cell.Param))
		r.flow.jump, r.flow.jumpSet, r.flow.end = order, ok, !ok
	case 3:
		if cell.Param>>4 > 9 || cell.Param&15 > 9 {
			return nil
		}
		row := module.DecimalRow(cell.Param)
		if row >= rows {
			row = 0
		}
		r.flow.row, r.flow.breakSet, r.flow.end = row, true, false
	case 4, 5, 6, 9, 10, 11, 12, 17, 18, 22:
	case 7:
		module.Remember(&state.porta, cell.Param)
	case 8, 21:
		if cell.Param&0xf0 != 0 {
			state.vibrato = cell.Param
		} else if cell.Param != 0 {
			state.vibrato = state.vibrato&0xf0 | cell.Param
		}
	case 15:
		module.Remember(&state.offset, cell.Param)
	case 13, 14, 16, 23, 24, 25, 26:
		// Native Scream Tracker 3 reserves these commands or uses them
		// for information outside the playback stream.
	case 19:
		switch state.effect >> 4 {
		case 0, 1, 2:
			// Finetune and glissando are applied after loading the row note.
			// The pinned ST3.21 replay leaves the legacy SB filter inactive.
		case 3:
			state.vibratoWave = state.effect & 7
		case 4:
			state.tremoloWave = state.effect & 7
		case 8:
			state.pan, state.hasPan = state.effect&15, true
		case 10:
			// Applied only by the Sound Blaster Pro mixer.
		case 11:
			return r.patternLoop(ctx, int(state.effect&15))
		case 12, 13:
		case 14:
			if ctx.RowRepeat() == 0 && r.rowDelay == 0 {
				r.rowDelay = int(state.effect & 15)
			}
		case 5, 6, 7, 9, 15:
			// Reserved S subcommands have no native playback effect.
		default:
			return fmt.Errorf("unsupported S command S%02X", state.effect)
		}
	case 20:
		if r.clock != GravisClock && cell.Param <= 32 {
			return nil
		}
		return ctx.SetTickDuration(r.secondsPerTick(int(cell.Param)))
	default:
		return fmt.Errorf("unsupported command %02X %02X", cell.Command, cell.Param)
	}
	return nil
}

type patternFlow struct {
	jump, row                    int
	jumpSet, breakSet, end, loop bool
}

func (r *Replay[T]) finishRowCommands(ctx *sequencer.TickContext) error {
	if r.flow.loop || r.loops > 0 && ctx.Position().Row < rows-1 {
		r.flow.loop = false
		return nil
	}
	if r.flow.end || r.flow.jumpSet && r.enteredRows[r.flow.jump][r.flow.row] {
		ctx.EndSong()
	} else if r.flow.jumpSet || r.flow.breakSet {
		if r.flow.jumpSet {
			if err := ctx.JumpOrder(r.flow.jump); err != nil {
				return err
			}
			r.jumpPending = true
		}
		if err := ctx.BreakPattern(r.flow.row); err != nil {
			return err
		}
	} else if ctx.RowRepeat() == 0 && ctx.Position().Row < rows-1 {
		return ctx.RepeatRow(r.rowDelay)
	}
	r.flow = patternFlow{}
	return nil
}

func (r *Replay[T]) patternLoop(ctx *sequencer.TickContext, count int) error {
	row := ctx.Position().Row
	if count == 0 {
		r.loopRow = row
		return nil
	}
	if r.loops == 0 {
		r.loops = count + 1
	}
	r.loops--
	if r.loops > 0 {
		r.flow.loop = true
		return ctx.LoopRow(r.loopRow)
	}
	r.loopRow = row + 1
	return nil
}

func (r *Replay[T]) slide(ctx *sequencer.TickContext, index int, command uint8) error {
	state := &r.channels[index]
	ch := sequencer.ChannelID(index)
	opl := isOPL(r.module.ChannelSettings[index])
	first := ctx.Tick() == 0
	if first && (command == 0 || command == 4) {
		state.retrigger = 0
	}
	if first && command != 0 && command != 4 && command != 9 {
		state.tremorTicks, state.tremorOn = 0, true
	}
	if first && command != 0 && command != 4 && command != 8 && command != 11 && command != 18 && command != 21 {
		state.phase |= 0x80
	}
	if command == 19 {
		value := int(state.effect & 15)
		switch state.effect >> 4 {
		case 1:
			if first {
				state.glissando = value != 0
			}
		case 2:
			if first {
				state.activeRate = int64(s3mFinetune[value])
			}
		case 8:
			if first {
				if r.hardware != nil && !opl {
					if r.hardware.gus != nil {
						channel := r.hardwareVoice(index)
						if r.hardware.stereo {
							channel.pan = value
						}
						channel.gusRestart = true
					}
					return nil
				}
				return module.Emit(ctx, ch, synth.SetPanAt(ctx.Frame(), r.pan(index)))
			}
		case 12:
			if value > 0 && ctx.Tick() == value {
				if r.hardware != nil && !opl {
					r.hardwareVoice(index).step = 0
					return nil
				}
				return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), 0))
			}
		case 10:
			if first && r.hardware != nil && !opl && value < 8 {
				r.hardwareVoice(index).stereo = value
			}
		case 13:
			if value > 0 && ctx.Tick() == value {
				pattern := r.module.Orders[r.orders[ctx.Position().Order]]
				return r.playCell(ctx, index, r.module.Patterns[pattern][ctx.Position().Row][index])
			}
		}
	}
	if command == 17 {
		interval := int(state.effect & 15)
		state.retrigger++
		if interval == 0 || state.retrigger <= interval {
			return nil
		}
		state.retrigger = 1
		if r.hardware != nil && !opl {
			channel := r.hardwareVoice(index)
			channel.position = 0
			channel.gusRestart = true
			state.volume = retriggerVolume(state.volume, state.effect>>4)
			r.setHardwareVolume(index)
			return nil
		}
		if opl {
			state.volume = retriggerVolume(state.volume, state.effect>>4)
			return nil
		}
		if state.period == 0 || state.selected == 0 || r.module.Samples[state.selected-1].PCM.Frames() == 0 {
			return nil
		}
		state.volume = retriggerVolume(state.volume, state.effect>>4)
		return module.Trigger(ctx, ch, sequencer.InstrumentID(state.selected),
			r.sourceRate(state.period), r.gain(state.volume), r.pan(index))
	}
	if command == 9 {
		if state.tremorTicks > 0 {
			state.tremorTicks--
			return nil
		}
		state.tremorOn = !state.tremorOn
		state.volume = 0
		state.tremorTicks = state.effect & 15
		if state.tremorOn {
			state.volume = state.baseVolume
			state.tremorTicks = state.effect >> 4
		}
		if r.hardware != nil && !opl {
			r.setHardwareVolume(index)
			return nil
		}
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), r.gain(state.volume)))
	}
	if command == 18 && !first && state.baseVolume > 0 {
		delta := r.modulationDelta(state, state.tremoloWave, state.effect, 7)
		state.volume = min(max(state.baseVolume+delta, 0), 63)
		if r.hardware != nil && !opl {
			r.setHardwareVolume(index)
			return nil
		}
		return module.Emit(ctx, ch, synth.SetGainAt(ctx.Frame(), r.gain(state.volume)))
	}
	if command == 22 && !first && state.commandParam <= 64 && r.global != state.commandParam {
		r.global = state.commandParam
		if r.hardware != nil {
			return nil
		}
		for channel := range r.channels {
			gain := r.gain(r.channels[channel].volume)
			if err := module.Emit(ctx, sequencer.ChannelID(channel), synth.SetGainAt(ctx.Frame(), gain)); err != nil {
				return err
			}
		}
		return nil
	}
	if command == 4 || command == 11 || command == 12 {
		if command != 4 && first {
			return nil
		}
		delta, apply := volumeSlide(state.effect, first, r.fastVolumeSlides())
		if !apply {
			return nil
		}
		state.volume = min(max(state.volume+delta, 0), 63)
		if err := r.applyVolume(ctx, index); err != nil || command == 4 {
			return err
		}
	}
	if state.period <= 0 && (!tonePortamento(command) || first || state.target <= 0) {
		return nil
	}
	period := state.period
	switch command {
	case 5, 6:
		amount := pitchSlide(state.effect, first)
		if amount == 0 {
			return nil
		}
		if command == 6 {
			amount = -amount
		}
		minimum := 1.0
		if r.clock != IdealClock || opl {
			minimum = 0
			if state.modulated {
				period = state.playedPeriod
			}
		}
		state.period = min(max(period+float64(amount), minimum), 32767)
		period = state.period
	case 7, 12:
		if first || state.target <= 0 {
			return nil
		}
		if state.period == 0 {
			state.period = state.target
		}
		if state.period == state.target {
			return nil
		}
		state.period = module.ApproachPeriod(state.period, state.target, float64(state.porta)*4)
		period = state.period
		if state.glissando {
			period = glissandoPeriod(period, state.activeRate)
		}
	case 8, 11, 21:
		if first {
			return nil
		}
		shift := uint(5)
		if r.module.Flags&1 != 0 {
			shift--
		}
		if command == 21 {
			shift += 2
		}
		period += float64(r.modulationDelta(state, state.vibratoWave, state.vibrato, shift))
	case 10:
		add := int(state.effect >> 4)
		switch ctx.Tick() % 3 {
		case 0:
			add = 0
		case 2:
			add = int(state.effect & 15)
		}
		key := int(state.note>>4)*12 + int(state.note&15) + add
		note := uint8(key/12*16 + key%12)
		period = r.samplePeriod(note, state.activeRate)
		if opl {
			period = nativePeriod(note, state.activeRate)
		}
	default:
		return nil
	}
	state.modulated = period != state.period
	state.playedPeriod = period
	if (r.hardware != nil || opl) && r.module.Flags&16 != 0 {
		minimum, maximum := r.periodLimits()
		state.period = min(max(state.period, minimum), maximum)
	}
	return r.applyPeriod(ctx, index, period)
}

var s3mFinetune = [...]int{8363, 8413, 8463, 8529, 8581, 8651, 8723, 8757,
	7895, 7941, 7985, 8046, 8107, 8169, 8232, 8280}

func glissandoPeriod(period float64, rate int64) float64 {
	if rate == 0 {
		return period
	}
	scaled := int64(period) * rate / 8363
	if scaled <= 0 || scaled > 65535 {
		return period
	}
	octave := uint8(0)
	for half := (13696 + nativePeriods[11]) / 2; half >= scaled && octave < 15; half >>= 1 {
		octave++
	}
	key, distance := uint8(0), int64(32767)
	// The ST3 search stops before B. B is encountered as the next octave.
	for k := range 11 {
		delta := nativePeriods[k]>>octave - scaled
		if delta < 0 {
			delta = -delta
		}
		if delta < distance {
			key, distance = uint8(k), delta
		}
	}
	return nativePeriod(octave<<4|key, rate)
}

func (r *Replay[T]) applyVolume(ctx *sequencer.TickContext, index int) error {
	if isOPL(r.module.ChannelSettings[index]) {
		return r.setOPLVolume(ctx, index)
	}
	if r.hardware != nil {
		r.setHardwareVolume(index)
		return nil
	}
	return module.Emit(
		ctx,
		sequencer.ChannelID(index),
		synth.SetGainAt(ctx.Frame(), r.gain(r.channels[index].volume)),
	)
}

func (r *Replay[T]) applyPeriod(ctx *sequencer.TickContext, index int, period float64) error {
	if setting := r.module.ChannelSettings[index]; isOPL(setting) {
		if r.channels[index].selected == 0 {
			return nil
		}
		return r.setOPLNote(ctx, setting-16, period, false)
	}
	if r.hardware != nil {
		r.setHardwarePeriod(index, period)
		return nil
	}
	return module.SetSourceRate(ctx, sequencer.ChannelID(index), r.sourceRate(period))
}

func (r *Replay[T]) modulationDelta(state *channelState, wave, parameter uint8, shift uint) int {
	phase := state.phase & 0x7f
	if wave < 4 && state.phase&0x80 != 0 {
		phase = 0
	}
	index := int(phase >> 1)
	var value int
	switch wave & 3 {
	case 1:
		if index != 0 {
			value = index*8 - 256
		}
	case 2:
		if index < 32 {
			value = 255
		}
	default:
		value = int(255 * math.Sin(float64(index)*math.Pi/32))
	}
	if wave&3 == 3 {
		phase += uint8(r.random & 0x1e)
	}
	state.phase = (phase + (parameter>>4)*2) & 0x7e
	return value * int(parameter&15) >> shift
}

func (r *Replay[T]) fastVolumeSlides() bool {
	return r.module.Flags&0x40 != 0 || r.module.Version == 0x1300
}

func tonePortamento(command uint8) bool { return command == 7 || command == 12 }

func volumeSlide(parameter uint8, first, fast bool) (int, bool) {
	up, down := int(parameter>>4), int(parameter&15)
	switch {
	case down == 15 && up != 0:
		return up, first
	case up == 15 && down != 0:
		return -down, first
	case parameter == 0x0f:
		return -15, true
	case parameter == 0xf0:
		return 15, true
	case first && !fast:
		return 0, false
	case down != 0:
		return -down, true
	default:
		return up, true
	}
}

func pitchSlide(parameter uint8, first bool) int {
	switch {
	case !first && parameter < 0xe0:
		return int(parameter) * 4
	case first && parameter > 0xf0:
		return int(parameter&15) * 4
	case first && parameter > 0xe0:
		return int(parameter & 15)
	default:
		return 0
	}
}

func retriggerVolume(volume int, command uint8) int {
	switch command {
	case 1, 2, 3, 4, 5:
		volume -= 1 << (command - 1)
	case 6:
		volume = volume * 10 / 16
	case 7:
		volume /= 2
	case 9, 10, 11, 12, 13:
		volume += 1 << (command - 9)
	case 14:
		volume = volume * 24 / 16
	case 15:
		volume *= 2
	}
	return min(max(volume, 0), 63)
}
