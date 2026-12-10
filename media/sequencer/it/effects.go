package it

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
)

func (r *Replay[T]) rowEffect(ctx *sequencer.TickContext, state *channelState, cell Cell) error {
	switch cell.Command {
	case 0:
	case 1:
		if cell.Param != 0 {
			r.speed = int(cell.Param)
			return ctx.SetSpeed(r.speed)
		}
	case 2:
		order, ok := module.ResolveOrder(r.orders, int(cell.Param))
		if !ok {
			ctx.EndSong()
			return nil
		}
		r.pendingJump = order
		r.row.forceAdvance, r.row.loop = true, -1
	case 3:
		row := int(cell.Param)
		if row >= 200 {
			row = 0
		}
		if !r.row.looping {
			r.pendingBreak = row
			r.row.forceAdvance = true
		}
	case 4, 11, 12:
		module.Remember(&state.volumeSlide, cell.Param)
		state.volume = min(64, max(0, state.volume+slideDelta(state.volumeSlide, true, true)))
	case 5, 6:
		r.rememberPitch(state, cell.Command, cell.Param)
	case 7:
		// Gxx latches its initial speed before the volume column.
	case 8, 21:
		depth := cell.Param & 15
		if cell.Command == 8 {
			depth *= 4
		}
		r.rememberVibrato(state, (cell.Param>>4)*4, depth)
		if cell.has(1) && (cell.Note < 120 || cell.Command == 21) {
			state.vibrato.position, state.vibrato.last = 0, 0
		}
	case 9:
		module.Remember(&state.tremor, cell.Param)
	case 10:
		module.Remember(&state.arpeggio, cell.Param)
	case 13:
		if cell.Param <= 64 {
			state.channelVolume = int(cell.Param)
		}
	case 14:
		module.Remember(&state.channelSlide, cell.Param)
		state.channelVolume = min(64, max(0, state.channelVolume+slideDelta(state.channelSlide, true, false)))
	case 15:
		module.Remember(&state.offset, cell.Param)
	case 16:
		module.Remember(&state.panSlide, cell.Param)
		if !state.surround {
			state.setPan(min(1, max(-1, state.pan+float64(slideDelta(state.panSlide, true, false))/32)), false)
		}
	case 17:
		module.Remember(&state.retrig, cell.Param)
		if cell.has(1) {
			state.retrigCounter = int(state.retrig & 15)
		}
	case 18:
		module.Remember(&state.tremolo.speed, (cell.Param>>4)*4)
		module.Remember(&state.tremolo.depth, (cell.Param&15)*2)
	case 19:
		switch state.rowSpecial >> 4 {
		case 3, 4, 5:
			if value := state.rowSpecial & 15; value <= 3 {
				switch state.rowSpecial >> 4 {
				case 3:
					state.vibrato.wave = value
				case 4:
					state.tremolo.wave = value
				case 5:
					state.panbrello.wave, state.panbrello.position = value, 0
				}
			}
		case 6:
			r.row.extra += int(state.rowSpecial & 15)
		case 8:
			value := int(state.rowSpecial & 15)
			state.setPan(float64((value*17+2)>>2)/32-1, false)
		case 9:
			if state.rowSpecial&15 == 1 {
				state.setPan(0, true)
			}
		case 10:
			state.highOffset = state.rowSpecial & 15
		case 11:
			count := int(state.rowSpecial & 15)
			if count == 0 {
				state.loopStart = ctx.Position().Row
			} else {
				if state.loopCount == 0 {
					state.loopCount = count
				} else {
					state.loopCount--
					if state.loopCount == 0 {
						state.loopStart = ctx.Position().Row + 1
						return nil
					}
				}
				start := state.loopStart
				pattern := r.module.Orders[r.orders[ctx.Position().Order]]
				r.row.looping = true
				if start < len(r.module.Patterns[pattern]) {
					r.row.loop, r.row.forceAdvance = start, false
				} else {
					r.row.loop, r.row.forceAdvance = -1, true
				}
			}
		case 14:
			if !r.row.delayed {
				r.row.delayed, r.row.delay = true, int(state.rowSpecial&15)
			}
		case 15:
			state.macro = state.rowSpecial & 15
		}
	case 20:
		module.Remember(&state.tempo, cell.Param)
		if state.tempo >= 32 {
			r.tempo = int(state.tempo)
		}
	case 22:
		if cell.Param <= 128 {
			r.globalVolume = int(cell.Param)
		}
	case 23:
		module.Remember(&state.globalSlide, cell.Param)
		r.globalVolume = min(128, max(0, r.globalVolume+slideDelta(state.globalSlide, true, false)))
	case 24:
		state.setPan(float64((int(cell.Param)+2)>>2)/32-1, false)
	case 25:
		module.Remember(&state.panbrello.speed, cell.Param>>4)
		module.Remember(&state.panbrello.depth, (cell.Param&15)*2)
	case 26:
		// The macro reads the voice selected by the current row.
	default:
		return fmt.Errorf("unsupported command %c%02X", 'A'+cell.Command-1, cell.Param)
	}
	return nil
}

func (r *Replay[T]) tickEffect(state *channelState, command uint8) {
	switch command {
	case 4, 11, 12:
		state.volume = min(64, max(0, state.volume+slideDelta(state.volumeSlide, false, true)))
		if command == 12 {
			speed := state.effectPorta
			if speed == 0 && state.hasTarget && state.hasPitch {
				// A zero-speed portamento leaves the direction unset. A
				// regular volume slide can still schedule its downwards
				// target check, while a fine slide runs only at row start.
				if state.volumeSlide>>4 != 0 && state.volumeSlide&15 != 0 {
					return
				}
				if state.period > state.target {
					state.period, state.hasTarget = state.target, false
				} else if state.period < state.target && r.module.Flags&8 != 0 && !r.options.ImpulseTrackerWAV {
					frequency := max(r.sourceRate(state.target), math.Round(r.sourceRate(state.period))-1)
					state.period = r.periodForFrequency(frequency)
				}
			} else {
				r.slidePorta(state, speed)
			}
		}
	case 7:
		r.slidePorta(state, state.effectPorta)
	case 14:
		state.channelVolume = min(64, max(0, state.channelVolume+slideDelta(state.channelSlide, false, false)))
	case 16:
		if !state.surround {
			state.setPan(min(1, max(-1, state.pan+float64(slideDelta(state.panSlide, false, false))/32)), false)
		}
	case 20:
		if state.tempo > 0 && state.tempo < 32 {
			delta := -int(state.tempo)
			if state.tempo >= 16 {
				delta = int(state.tempo & 15)
			}
			r.tempo = min(255, max(32, r.tempo+delta))
		}
	case 23:
		r.globalVolume = min(128, max(0, r.globalVolume+slideDelta(state.globalSlide, false, false)))
	default:
		r.slidePitch(state, command)
	}
}

func slideDelta(param uint8, first, fastVolume bool) int {
	up, down := int(param>>4), int(param&15)
	switch {
	case up == 0 || down == 0:
		if !first || fastVolume && (up == 15 || down == 15) {
			return up - down
		}
	case !first:
	case down == 15:
		return up
	case up == 15:
		return -down
	}
	return 0
}

func (r *Replay[T]) finePitch(state *channelState, command uint8) {
	if !state.hasPitch || state.pitch < 0xe0 || command != 5 && command != 6 {
		return
	}
	delta := float64(state.pitch & 15)
	if state.pitch >= 0xf0 {
		delta *= 4
	}
	if command == 6 {
		delta = -delta
	}
	r.shiftPitch(state, delta)
}
