package s3m

import (
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/internal/module"
	"github.com/BeatGlow/audio/synth"
)

const (
	oplChannel    = sequencer.ChannelID(channels)
	oplInstrument = sequencer.InstrumentID(256)
)

var oplSlots = [9]uint8{0, 1, 2, 8, 9, 10, 16, 17, 18}

func isOPL(setting uint8) bool { return 16 <= setting && setting < 25 }

func (r *Replay[T]) playOPLCell(ctx *sequencer.TickContext, index int, cell Cell) error {
	state := &r.channels[index]
	ch := r.module.ChannelSettings[index] - 16
	if !cell.HasNote && !cell.HasVolume && !cell.HasEffect {
		if state.modulated {
			state.modulated = false
			state.playedPeriod = state.period
			return r.setOPLNote(ctx, ch, state.period, false)
		}
		return nil
	}
	if !r.oplStarted {
		if _, err := ctx.StartVoice(oplChannel, oplInstrument, synth.Trigger{Gain: 1}, sequencer.CutPrior); err != nil {
			return err
		}
		r.oplStarted = true
		if r.hardware != nil {
			r.hardware.adlib = true
		}
		for i := range r.oplRegisters {
			r.oplRegisters[i] = 0xfc
		}
		// Enable wave select so the instrument waveforms apply (C: approved
		// by the user 2026-12-10; the chip needs $01 bit 5, S: YM3812
		// application manual, page 9, 3-1-1).
		if err := r.writeOPL(ctx, 0x01, 0x20); err != nil {
			return err
		}
		empty := [12]uint8{2: 63, 3: 63}
		for i := range oplSlots {
			ch := uint8(i)
			if err := r.loadOPLPatch(ctx, ch, empty); err != nil {
				return err
			}
			if err := r.writeOPL(ctx, 0xa0+ch, 0); err != nil {
				return err
			}
			if err := r.writeOPL(ctx, 0xb0+ch, 0); err != nil {
				return err
			}
		}
	}
	gainChanged := false
	if cell.HasNote && cell.Instrument != 0 && int(cell.Instrument) <= len(r.module.Samples) {
		patch := &r.module.Samples[cell.Instrument-1]
		if patch.Type != 2 {
			state.selected = 0
			return nil
		}
		if state.selected != cell.Instrument {
			if err := r.loadOPLPatch(ctx, ch, patch.AdLib); err != nil {
				return err
			}
			state.selected = cell.Instrument
		}
		state.activeRate = int64(uint16(patch.C2Speed))
		if state.activeRate < 1000 {
			state.activeRate = 8363
		}
		state.volume = int(patch.Volume)
		gainChanged = true
	}
	if state.selected == 0 {
		return nil
	}
	if cell.HasNote {
		switch {
		case cell.Note == 254:
			state.period = 0
			state.playedPeriod, state.target, state.modulated = 0, 0, false
			if err := r.setOPLNote(ctx, ch, 0, false); err != nil {
				return err
			}
		case cell.Note < 254:
			state.note = cell.Note
			period := nativePeriod(cell.Note, state.activeRate)
			state.target = period
			version := r.module.Version
			brokenPortamento := version > 0x1301 && version <= 0x1320 || version >= 0x5131 && version <= 0x5fff
			if cell.Command != 7 || brokenPortamento {
				state.period = period
			}
			if cell.Command != 7 {
				state.phase, state.modulated = 0, false
				state.playedPeriod = period
				if err := r.setOPLNote(ctx, ch, period, true); err != nil {
					return err
				}
			} else if brokenPortamento {
				state.modulated = state.playedPeriod != state.period
			}
		}
	}
	if cell.HasVolume {
		state.volume = min(int(cell.Volume), 63)
		state.baseVolume = state.volume
		gainChanged = true
	}
	if gainChanged {
		return r.setOPLVolume(ctx, index)
	}
	if state.modulated && (cell.Command == 0 || cell.Command == 4) {
		state.modulated = false
		state.playedPeriod = state.period
		return r.setOPLNote(ctx, ch, state.period, false)
	}
	return nil
}

var nativePeriods = [...]int64{27392, 25856, 24384, 23040, 21696, 20480, 19328, 18240, 17216, 16256, 15360, 14512}
var nativeOctaves = [...]uint8{0, 1, 2, 3, 4, 5, 6, 7, 0, 5, 11, 17, 27, 32, 42, 47}

func nativePeriod(note uint8, rate int64) float64 {
	if rate == 0 {
		return 32767
	}
	period := nativePeriods[min(note&15, 11)] >> (nativeOctaves[note>>4] & 31)
	return float64(min(period*8363/rate, 32767))
}

func (r *Replay[T]) loadOPLPatch(ctx *sequencer.TickContext, ch uint8, patch [12]uint8) error {
	for pair, address := range [...]uint8{0x20, 0x40, 0x60, 0x80, 0xe0} {
		slot := address + oplSlots[ch]
		if err := r.writeOPL(ctx, slot, patch[2*pair]); err != nil {
			return err
		}
		if err := r.writeOPL(ctx, slot+3, patch[2*pair+1]); err != nil {
			return err
		}
	}
	return r.writeOPL(ctx, 0xc0+ch, patch[10])
}

func (r *Replay[T]) setOPLNote(ctx *sequencer.TickContext, ch uint8, period float64, restart bool) error {
	if period == 0 {
		return r.writeOPL(ctx, 0xb0+ch, r.oplRegisters[0xb0+ch]&^0x20)
	}
	lower, upper := r.periodLimits()
	hz := 2 * (14317056 / int(min(max(period, lower), upper)))
	block := uint8(0)
	for hz >= 3125 {
		block++
		hz >>= 1
	}
	fnum := hz * 1024 / 3125
	lo, hi := uint8(fnum), block<<2|0x20|uint8(fnum>>8)
	if err := r.writeOPL(ctx, 0xa0+ch, lo); err != nil {
		return err
	}
	if restart {
		if err := r.writeOPL(ctx, 0xb0+ch, hi&^0x20); err != nil {
			return err
		}
	}
	return r.writeOPL(ctx, 0xb0+ch, hi)
}

func (r *Replay[T]) setOPLVolume(ctx *sequencer.TickContext, index int) error {
	state := &r.channels[index]
	if state.selected == 0 {
		return nil
	}
	ch := r.module.ChannelSettings[index] - 16
	patch := r.module.Samples[state.selected-1].AdLib
	level := func(reg uint8) uint8 {
		output := 63 - int(reg&63)
		volume := min(max(state.volume, 0), 63)
		if volume > 0 {
			output = output * (volume + 1) / 64
		} else {
			output = 0
		}
		return reg&0xc0 | uint8(63-output)
	}
	if patch[10]&1 != 0 {
		if err := r.writeOPL(ctx, 0x40+oplSlots[ch], level(patch[2])); err != nil {
			return err
		}
	}
	return r.writeOPL(ctx, 0x43+oplSlots[ch], level(patch[3]))
}

func (r *Replay[T]) writeOPL(ctx *sequencer.TickContext, address, value uint8) error {
	if r.oplRegisters[address] == value {
		return nil
	}
	r.oplRegisters[address] = value
	return module.Emit(ctx, oplChannel, synth.VoiceEvent{
		Frame: ctx.Frame(),
		Control: synth.OPLWrite{
			Address: uint16(address),
			Value:   value,
		},
	})
}
