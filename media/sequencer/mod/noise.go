package mod

import (
	"fmt"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

// NoiseTracker 2.0 NormalReplay V1.1 uses raw periods and assigns the
// entire E command to the LED filter. The later-tick effects do not run
// when a new note is played.
func (r *Replay[T]) playNoiseRow(ctx *sequencer.TickContext, index int, cell Cell, flow *rowCommands) error {
	state := &r.channels[index]
	state.cell = cell
	if cell.Sample > slots {
		return fmt.Errorf("invalid sample %d", cell.Sample)
	}
	if cell.Sample != 0 {
		r.selectSample(index, cell.Sample)
		state.fineTune = 0
	}
	if cell.Period != 0 {
		switch {
		case state.start >= state.end:
			// With no sample to restart, the original turns off channel DMA.
			if err := module.Emit(ctx, sequencer.ChannelID(index), synth.CutAt(ctx.Frame())); err != nil {
				return err
			}
		case cell.Effect == 3 || cell.Effect == 5:
			state.target = int(cell.Period)
			state.portaUp = state.period > state.target
			if state.period == state.target {
				state.target = 0
				return r.setVolume(ctx, index, state.volume)
			}
		default:
			state.period = int(cell.Period)
			state.vibrato.position = 0
			if err := r.trigger(ctx, index, false); err != nil {
				return err
			}
		}
	}
	switch cell.Effect {
	case 0xb:
		flow.jump, flow.breakPattern = true, true
		flow.order = int(cell.Param & 0x7f)
	case 0xc:
		state.volume = min(int(cell.Param), 64)
	case 0xd:
		flow.breakPattern = true
	case 0xe:
		r.mixer.setLEDFilter(cell.Param&1 == 0)
	case 0xf:
		r.speed = max(1, min(cell.Param, 31))
		if err := ctx.SetSpeed(int(r.speed)); err != nil {
			return err
		}
	}
	return r.setVolume(ctx, index, state.volume)
}

func (r *Replay[T]) playNoiseEffects(ctx *sequencer.TickContext, index int) error {
	state := &r.channels[index]
	effect, param := state.cell.Effect, state.cell.Param
	period := state.period
	switch effect {
	case 0:
		if param != 0 {
			period = noiseArpeggioPeriod(period, param, ctx.Tick())
		}
	case 1:
		state.period = max(period-int(param), 113)
		period = state.period
	case 2:
		state.period = min(period+int(param), 856)
		period = state.period
	case 3, 5:
		if effect == 3 && param != 0 {
			state.portaSpeed = int(param)
		}
		period = state.tonePortamento()
	case 4, 6:
		if effect == 4 && param != 0 {
			// A nonzero byte replaces both nibbles, including a zero speed
			// or depth. The entire previous byte is reused only for 400.
			state.vibrato.speed, state.vibrato.depth = (param>>4)*4, param&15
		}
		period += state.vibrato.advance(7, 0)
	}
	if effect == 5 || effect == 6 || effect == 0xa {
		state.volume = module.SlideVolume(state.volume, param)
	}
	if err := r.setPeriod(ctx, index, period); err != nil {
		return err
	}
	return r.setVolume(ctx, index, state.volume)
}

func noiseArpeggioPeriod(period int, param uint8, tick int) int {
	var semitones int
	switch tick % 3 {
	case 1:
		semitones = int(param >> 4)
	case 2:
		semitones = int(param & 15)
	default:
		return period
	}
	table := &periods[0]
	note := periodIndex(table, period&0xfff) + semitones
	if note < len(table) {
		return table[note]
	}
	// NoiseTracker's period table ends in a zero word. Higher indices
	// would address saved player data or load-address-dependent pointers.
	return 0
}
