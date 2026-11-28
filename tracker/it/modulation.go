package it

import (
	"math"
	"math/bits"

	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/internal/module"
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

func (r *Replay[T]) renderTick(ctx *tracker.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	ch := tracker.ChannelID(index)
	if _, active := ctx.ForegroundVoice(ch); !active || state.period <= 0 {
		return nil
	}
	command := uint8(0)
	if cell.has(8) {
		command = cell.Command
	}
	column, _ := cell.volumeEffect()
	first := ctx.Tick() == 0
	oldEffects := r.module.Flags&16 != 0
	gain, pan, frequency := r.voiceGain(index, state.volume), state.pan, r.sourceRate(state.period)

	if command == 17 && (!first || !cell.has(1)) {
		state.retrigCounter--
		if state.retrigCounter <= 0 {
			state.retrigCounter = int(state.retrig & 15)
			state.volume = retrigVolume(state.volume, state.retrig>>4)
			gain = r.voiceGain(index, state.volume)
			if err := module.Emit(ctx, ch, synth.RetriggerAt(ctx.Frame(), 0, false)); err != nil {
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
			gain = 0
		}
	}
	if command == 18 {
		delta := r.oscillate(&state.tremolo, !first || !oldEffects)
		gain = r.voiceGain(index, min(64, max(0, state.volume+delta)))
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
	if command == 8 || command == 11 || command == 21 || column == volumeVibrato {
		delta := r.oscillate(&state.vibrato, !first || !oldEffects)
		if oldEffects {
			delta = -delta
		}
		if r.module.Flags&8 != 0 {
			frequency = r.linearModulation(frequency, float64(delta))
		} else {
			frequency = r.sourceRate(max(1, state.period-float64(delta)))
		}
	}
	if command == 10 {
		var semitones uint8
		switch ctx.Tick() % 3 {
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
	voice.gain, voice.pan, voice.frequency = gain, pan, frequency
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
	multiplier := math.Exp2(amount / 768)
	if r.options.ImpulseTrackerWAV {
		return math.RoundToEven(math.Round(frequency) * float64(float32(multiplier)))
	}
	return frequency * multiplier
}
