package xm

import (
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/internal/module"
)

func (s *channelState) retriggerAtTickZero(volumeColumn uint8) bool {
	switch volumeColumn >> 4 {
	case 1, 2, 3, 4, 5, 8, 9:
		return s.volume == 0
	case 0xa, 0xc:
		return volumeColumn&15 == 0
	default:
		return volumeColumn == 0
	}
}

func (r *Replay[T]) multiRetrigger(ctx *tracker.TickContext, index int, volumeColumn uint8) error {
	state := &r.channels[index]
	state.retriggerCounter++
	if state.retriggerCounter < state.retriggerInterval {
		return nil
	}
	state.retriggerCounter = 0
	volume, code := state.volume, state.retriggerVolume
	switch {
	case code >= 1 && code <= 5:
		volume -= 1 << (code - 1)
	case code == 6:
		volume = volume/2 + volume/8 + volume/16
	case code == 7:
		volume /= 2
	case code >= 9 && code <= 13:
		volume += 1 << (code - 9)
	case code == 14:
		volume += volume / 2
	case code == 15:
		volume *= 2
	}
	state.setVolume(min(64, max(0, volume)))
	switch {
	case volumeColumn >= 0x10 && volumeColumn <= 0x50:
		state.setVolume(int(volumeColumn) - 16)
	case volumeColumn>>4 == 0xc:
		state.pan = int(volumeColumn&15) * 16
	}
	if state.note == 0 {
		return nil
	}
	ch := tracker.ChannelID(index)
	if _, active := ctx.ForegroundVoice(ch); !active {
		return r.playCell(ctx, index, Cell{Note: state.note})
	}
	state.period = r.notePeriod(state.note, state.relative, state.fineTune)
	state.outputPeriod = state.period
	return module.Emit(ctx, ch, synth.RetriggerAt(ctx.Frame(), 0, false))
}
