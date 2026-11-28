package it

import (
	"fmt"

	"github.com/BeatGlow/audio/tracker"

	"github.com/BeatGlow/audio/tracker/internal/module"
)

const macroOffset = 9 * 32

func (m *Module) readMacros(data []byte, offset int64) error {
	m.macros[0] = "F0F000z"
	for i := range 16 {
		m.macros[16+i] = fmt.Sprintf("F0F001%02X", i*8)
	}
	if m.Special&8 == 0 {
		return nil
	}
	if m.Special&2 != 0 {
		history, err := module.Span(data, offset, 2)
		if err != nil {
			return err
		}
		offset += 2 + int64(module.U16(history))*8
	}
	raw, err := module.Span(data, offset+macroOffset, int64(len(m.macros)*32))
	if err != nil {
		return err
	}
	for i := range m.macros {
		m.macros[i] = module.Name(raw[i*32 : (i+1)*32])
	}
	return nil
}

func (r *Replay[T]) applyMacro(ctx *tracker.TickContext, channel int, parameter uint8) {
	state := &r.channels[channel]
	index := int(state.macro)
	if parameter >= 128 {
		index = int(parameter) - 128 + 16
	}
	var value, nibbles uint8
	for _, symbol := range []byte(r.module.macros[index]) {
		var nibble uint8
		switch {
		case symbol >= '0' && symbol <= '9':
			nibble = symbol - '0'
		case symbol >= 'A' && symbol <= 'F':
			nibble = symbol - 'A' + 10
		default:
			if nibbles != 0 {
				r.macroByte(state, value)
				value, nibbles = 0, 0
			}
			switch symbol {
			case 'z':
				r.macroByte(state, parameter)
			case 'o':
				r.macroByte(state, state.offset)
			case 'h':
				r.macroByte(state, uint8(channel))
			case 'm':
				var direction uint8
				if ctx.VoiceRunningBackward(state.voice.id) {
					direction = 1
				}
				r.macroByte(state, direction)
			case 'n':
				r.macroByte(state, state.voice.note)
			case 'v':
				r.macroByte(state, uint8(min(127, max(1, int(r.gain(channel)*128)))))
			}
			continue
		}
		value = value<<4 | nibble
		nibbles++
		if nibbles == 2 {
			r.macroByte(state, value)
			value, nibbles = 0, 0
		}
	}
	if nibbles != 0 {
		r.macroByte(state, value)
	}
}

func (r *Replay[T]) macroByte(state *channelState, value uint8) {
	switch r.macroStep {
	case 0, 1:
		switch value {
		case 0xf0:
			r.macroStep++
			return
		case 0xfa, 0xfc, 0xff:
			for ch := range r.channels {
				r.channels[ch].cutoff, r.channels[ch].resonance = 127, 0
			}
		}
	case 2:
		if value < 2 {
			r.macroType = value
			r.macroStep++
			return
		}
	case 3:
		if value < 128 {
			if r.macroType == 0 {
				state.cutoff = value
			} else {
				state.resonance = value
			}
		}
	}
	r.macroStep = 0
}
