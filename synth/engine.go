package synth

// engine is the sound generator behind a [Bank]. A [Renderer] drives it from a
// single goroutine. Channels are zero-based MIDI channels.
//
// The synth owns the MIDI channel state: it resolves sustain and sostenuto
// before calling noteOff, and it reports controller changes through
// setChannel. The engine keeps the latest parameters of each channel and
// applies them to new and sounding notes.
type engine interface {
	// noteOn starts a note. velocity is 1 to 127. A note of the same key
	// that a pedal holds (see keyUp) keeps sounding.
	noteOn(channel, key, velocity uint8)
	// noteOff releases the notes started with channel and key.
	noteOff(channel, key uint8)
	// keyUp reports that a key went up while a pedal holds its note. The
	// note keeps sounding; its noteOff or pedalOff comes when the pedal
	// lets go.
	keyUp(channel, key uint8)
	// pedalOff releases the notes of a key that went up under a pedal
	// (keyUp) and leaves the note of that key that was struck again since
	// and is still down.
	pedalOff(channel, key uint8)
	// soundOff stops every note of a channel at once, without a release.
	soundOff(channel uint8)
	// programChange selects the instrument of a channel. bank is the bank
	// select value, MSB (CC 0) times 128 plus LSB (CC 32), current at the
	// program change. How it maps onto bank numbers is up to the engine;
	// the wavetable engine takes the MSB as the SoundFont bank number
	// (see [Preset.Bank]). Engines without banks ignore it.
	programChange(channel uint8, bank uint16, program uint8)
	// polyPressure reports the polyphonic key pressure of a held key.
	polyPressure(channel, key, value uint8)
	// resetPolyPressure sets the polyphonic key pressure of every note of a
	// channel, held, sustained or releasing, to 0.
	resetPolyPressure(channel uint8)
	// setChannel replaces the sound parameters of a channel.
	setChannel(channel uint8, p channelParams)
	// render overwrites left and right, which have equal length, with the
	// next frames of the mix at the engine's output rate.
	render(left, right []float32)
	// active reports whether any note is keyed on or still releasing, or
	// an effect tail is still sounding.
	active() bool
	// reset silences all notes and restores the power-on state, with
	// defaultChannelParams on every channel.
	reset()
}

// channelParams are the channel controls that shape the sound of an engine.
type channelParams struct {
	volume     uint8   // CC 7, 0 to 127.
	expression uint8   // CC 11, 0 to 127.
	pan        uint8   // CC 10, 0 hard left, 64 center, 127 hard right.
	modulation uint8   // CC 1, 0 to 127: vibrato depth.
	reverb     uint8   // CC 91, 0 to 127: reverb send level.
	chorus     uint8   // CC 93, 0 to 127: chorus send level.
	bend       float64 // pitch bend in semitones, the wheel times the RPN 0 range.
	tuning     float64 // channel fine and coarse tuning (RPN 1 and 2) in semitones.

	// The raw controls, for modulators and region selection.
	cc        [128]uint8 // every control change value, including the ones above.
	pressure  uint8      // channel pressure.
	wheel     uint16     // pitch wheel, 0 to 16383, 8192 centered.
	bendRange float64    // RPN 0 in semitones.
}

// defaultChannelParams is the state after power on and the volume, pan and
// effect sends that reset all controllers leaves alone, per General MIDI:
// reverb send 40, chorus send 0.
var defaultChannelParams = func() channelParams {
	p := channelParams{volume: 100, expression: 127, pan: 64, reverb: 40, wheel: bendCenter, bendRange: 2}
	p.cc[ccVolume], p.cc[ccExpression], p.cc[ccPan], p.cc[91] = 100, 127, 64, 40
	p.cc[ccRPNMSB], p.cc[ccRPNLSB] = rpnNull, rpnNull
	return p
}()
