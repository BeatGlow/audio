package it

import (
	"math"
	"math/bits"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
)

type oscillator struct {
	speed, depth, wave, position uint8
	last                         int
}

func (r *Replay[T]) random() uint8 {
	a, b := r.randomA, r.randomB
	first := bits.RotateLeft16(a+b, int(b&15)) ^ b
	second := b + bits.RotateLeft16(b, 8)
	r.randomA, r.randomB = first-(b+second+(second&1)), b+second
	return uint8(r.randomA)
}

func (r *Replay[T]) wave(kind, position uint8) int {
	switch kind {
	case 1:
		return (128 - int(position)) >> 1
	case 2:
		return int((position^255)&128) >> 1
	case 3:
		return int(r.random()&127) - 64
	default:
		return int(math.Round(64 * math.Sin(float64(position)*math.Pi/128)))
	}
}

func (r *Replay[T]) oscillate(osc *oscillator, advance bool) int {
	if advance {
		osc.position += osc.speed
		osc.last = r.wave(osc.wave, osc.position)
	}
	return (osc.last*int(osc.depth) + 32) >> 6
}

func (r *Replay[T]) rememberVibrato(state *channelState, speed, depth uint8) {
	if r.module.Flags&16 != 0 {
		depth *= 2
	}
	module.Remember(&state.vibrato.speed, speed)
	module.Remember(&state.vibrato.depth, depth)
}

func (r *Replay[T]) renderTick(ctx *sequencer.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	ch := sequencer.ChannelID(index)
	if _, active := ctx.ForegroundVoice(ch); !active || !state.hasPitch {
		return nil
	}
	command := uint8(0)
	if cell.has(8) {
		command = cell.Command
	}
	column, _ := cell.volumeEffect()
	effectTick := r.effectTick(ctx.Tick())
	first := effectTick == 0 || command == 19 && state.rowSpecial>>4 == 0xd && effectTick == max(1, int(state.rowSpecial&15))
	oldEffects := r.module.Flags&16 != 0
	volume := state.volume
	pan, frequency := state.pan, r.sourceRate(state.period)

	if command == 17 && (!first || !cell.has(1)) {
		state.retrigCounter--
		if state.retrigCounter <= 0 {
			state.retrigCounter = int(state.retrig & 15)
			state.volume = retrigVolume(state.volume, state.retrig>>4)
			volume = state.volume
			if err := r.retriggerVoice(ctx, index); err != nil {
				return err
			}
		}
	}
	if command == 9 {
		state.tremorRemaining--
		if state.tremorRemaining <= 0 {
			state.tremorOn = !state.tremorOn
			state.tremorRemaining = int(state.tremor & 15)
			if state.tremorOn {
				state.tremorRemaining = int(state.tremor >> 4)
			}
			if oldEffects {
				state.tremorRemaining++
			}
		}
		if !state.tremorOn {
			volume = 0
		}
	}
	if command == 18 {
		delta := r.oscillate(&state.tremolo, !first || !oldEffects)
		volume = min(64, max(0, state.volume+delta))
	}
	if command == 25 {
		if state.panbrello.wave == 3 {
			state.panbrello.position--
			if int8(state.panbrello.position) <= 0 {
				state.panbrello.position = state.panbrello.speed
				state.panbrello.last = r.wave(3, 0)
			}
			state.panMotion = float64(r.oscillate(&state.panbrello, false)) / 32
		} else {
			state.panMotion = float64(r.oscillate(&state.panbrello, true)) / 32
		}
	}
	for _, vibrato := range []bool{column == volumeVibrato, command == 8 || command == 11 || command == 21} {
		if !vibrato {
			continue
		}
		delta := r.oscillate(&state.vibrato, !first || !oldEffects)
		if oldEffects {
			delta = -delta
		}
		if r.module.Flags&8 != 0 {
			frequency = r.linearModulation(frequency, float64(delta))
		} else {
			frequency = r.sourceRate(max(1, r.periodForFrequency(frequency)-float64(delta)))
		}
	}
	if command == 10 {
		var semitones uint8
		switch effectTick % 3 {
		case 1:
			semitones = state.arpeggio >> 4
		case 2:
			semitones = state.arpeggio & 15
		}
		multiplier := math.Exp2(float64(semitones) / 12)
		if r.options.ImpulseTrackerWAV {
			frequency = float64(uint64(math.Round(frequency)) * uint64(math.Round(multiplier*65536)) >> 16)
		} else {
			frequency *= multiplier
		}
	}
	if r.module.Flags&1 == 0 {
		pan = 0
	}
	pan = min(1, max(-1, pan+state.panMotion))
	voice := &state.voice
	voice.nativeVolume, voice.nativeChannelVolume = volume, state.channelVolume
	voice.nativeNoteVolume, voice.baseFrequency = state.volume, r.sourceRate(state.period)
	voice.gain, voice.pan = r.voiceGain(index, state.volume), pan
	gain := voice.gain
	if volume != state.volume {
		gain = r.voiceGain(index, volume)
	}
	voice.cutoff, voice.resonance, voice.surround = state.cutoff, state.resonance, state.surround && r.module.Flags&1 != 0
	return r.advanceVoice(ctx, voice, gain*float64(r.globalVolume), pan, frequency)
}

func retrigVolume(volume int, code uint8) int {
	switch {
	case code >= 1 && code <= 5:
		volume -= 1 << (code - 1)
	case code == 6:
		volume = volume * 2 / 3
	case code == 7:
		volume /= 2
	case code >= 9 && code <= 13:
		volume += 1 << (code - 9)
	case code == 14:
		volume = volume * 3 / 2
	case code == 15:
		volume *= 2
	}
	return min(64, max(0, volume))
}

func (r *Replay[T]) linearModulation(frequency, amount float64) float64 {
	if !r.options.ImpulseTrackerWAV {
		return frequency * math.Exp2(amount/768)
	}
	if amount == 0 {
		return frequency
	}
	factor := linearSlideMultiplier(int(amount))
	return float64((uint64(math.Round(frequency)) * uint64(factor)) >> 16)
}

// IT 2.14 uses 16.16 frequency multipliers and truncates the product.
// Large slides index the coarse table after discarding the low two bits.
func linearSlideMultiplier(amount int) int {
	sign, denominator := 1, 768
	if amount < 0 {
		sign, amount = -1, -amount
	}
	if amount >= 16 {
		amount >>= 2
		denominator = 192
	}
	// These entries differ from the formula in the original IT slide tables.
	switch {
	case sign > 0 && denominator == 192:
		switch amount {
		case 21:
			return 70693
		case 35:
			return 73563
		case 108:
			return 96784
		case 152:
			return 113453
		case 201:
			return 135399
		case 243:
			return 156569
		}
	case sign < 0 && denominator == 192:
		switch amount {
		case 85:
			return 48128
		case 132:
			return 40639
		case 133:
			return 40566
		case 135:
			return 40253
		case 214:
			return 30226
		}
	case sign < 0:
		switch amount {
		case 7:
			return 65359
		case 11:
			return 64888
		case 15:
			return 64645
		}
	}
	value := int(math.Round(65536 * math.Exp2(float64(sign*amount)/float64(denominator))))
	if sign < 0 {
		return min(65535, value)
	}
	return value
}
