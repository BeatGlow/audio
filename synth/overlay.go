package synth

// Overlay returns a bank that plays the presets of top and falls back to
// base for every bank and program that top lacks. A channel plays top when
// top holds a preset with regions at exactly its bank select MSB, or MSB*128
// plus LSB, and program; channel 10 (index 9) plays top when top holds that
// percussion kit. This is how a song that carries a few instruments of its
// own, such as an RMI file with an embedded DLS collection, layers them over
// a General MIDI bank.
func Overlay(top *Wavetable, base Bank) Bank {
	if base == nil {
		base = DefaultBank()
	}
	return overlayBank{top: top, base: base}
}

type overlayBank struct {
	top  *Wavetable
	base Bank
}

func (b overlayBank) newEngine(rateHz int) engine {
	e := &overlayEngine{top: newWavetableEngine(b.top, rateHz), base: b.base.newEngine(rateHz)}
	e.reset()
	return e
}

// overlayEngine routes each channel to one of two engines. Both engines see
// every program and controller change, so a channel that switches between
// them keeps its parameters, and note offs go to both so that a note started
// before the switch still releases.
type overlayEngine struct {
	top    *wtEngine
	base   engine
	useTop [16]bool
	l, r   []float32 // scratch for the base mix.
}

// has reports whether top holds a sounding preset for a channel's exact bank
// and program.
func (e *overlayEngine) has(channel uint8, bank uint16, program uint8) bool {
	t := e.top
	keys := []uint32{presetKey(bank>>7, program)}
	if channel == wtDrumChannel {
		keys = []uint32{presetKey(DrumBank, program)}
	} else if bank&127 != 0 {
		keys = append(keys, presetKey(bank, program))
	}
	for _, k := range keys {
		if i, ok := t.lookup[k]; ok && len(t.wt.Presets[i].Regions) > 0 {
			return true
		}
	}
	return false
}

func (e *overlayEngine) noteOn(channel, key, velocity uint8) {
	if e.useTop[channel&15] {
		e.top.noteOn(channel, key, velocity)
	} else {
		e.base.noteOn(channel, key, velocity)
	}
}

func (e *overlayEngine) noteOff(channel, key uint8) {
	e.top.noteOff(channel, key)
	e.base.noteOff(channel, key)
}

func (e *overlayEngine) keyUp(channel, key uint8) {
	e.top.keyUp(channel, key)
	e.base.keyUp(channel, key)
}

func (e *overlayEngine) pedalOff(channel, key uint8) {
	e.top.pedalOff(channel, key)
	e.base.pedalOff(channel, key)
}

func (e *overlayEngine) soundOff(channel uint8) {
	e.top.soundOff(channel)
	e.base.soundOff(channel)
}

func (e *overlayEngine) programChange(channel uint8, bank uint16, program uint8) {
	e.top.programChange(channel, bank, program)
	e.base.programChange(channel, bank, program)
	e.useTop[channel&15] = e.has(channel, bank, program)
}

func (e *overlayEngine) setChannel(channel uint8, p channelParams) {
	e.top.setChannel(channel, p)
	e.base.setChannel(channel, p)
}

func (e *overlayEngine) polyPressure(channel, key, value uint8) {
	e.top.polyPressure(channel, key, value)
	e.base.polyPressure(channel, key, value)
}

func (e *overlayEngine) resetPolyPressure(channel uint8) {
	e.top.resetPolyPressure(channel)
	e.base.resetPolyPressure(channel)
}

func (e *overlayEngine) render(left, right []float32) {
	e.top.render(left, right)
	if cap(e.l) < len(left) {
		e.l, e.r = make([]float32, len(left)), make([]float32, len(left))
	}
	l, r := e.l[:len(left)], e.r[:len(left)]
	e.base.render(l, r)
	for i := range left {
		left[i] += l[i]
		right[i] += r[i]
	}
}

func (e *overlayEngine) active() bool { return e.top.active() || e.base.active() }

func (e *overlayEngine) reset() {
	e.top.reset()
	e.base.reset()
	for ch := range e.useTop {
		e.useTop[ch] = e.has(uint8(ch), 0, 0)
	}
}
