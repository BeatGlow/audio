package it

import (
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/tracker/internal/module"
)

const macroOffset = 9 * 32

func (m *Module) readMacros(data []byte, offset int64) error {
	m.macros[0] = "F0F000Z"
	for i := range 16 {
		m.macros[16+i] = "F0F001" + strconv.FormatInt(int64(i*8+256), 16)[1:]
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
		m.macros[i] = strings.ToUpper(strings.ReplaceAll(module.Name(raw[i*32:(i+1)*32]), " ", ""))
	}
	return nil
}

func (r *Replay[T]) applyMacro(state *channelState, parameter uint8) {
	index := int(state.macro)
	if parameter >= 128 {
		index = int(parameter) - 128 + 16
	}
	macro := r.module.macros[index]
	if len(macro) < 7 || !strings.HasPrefix(macro, "F0F00") {
		return
	}
	value := parameter & 127
	if macro[6] != 'Z' {
		if len(macro) < 8 {
			return
		}
		parsed, err := strconv.ParseUint(macro[6:8], 16, 7)
		if err != nil {
			return
		}
		value = uint8(parsed)
	}
	switch macro[5] {
	case '0':
		state.cutoff = value
	case '1':
		state.resonance = value
	}
}
