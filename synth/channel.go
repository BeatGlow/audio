package synth

import (
	"bytes"

	"github.com/BeatGlow/audio/synth/midi"
)

// Controller numbers handled by the synth.
const (
	ccModulation     = uint8(midi.CCModulation)
	ccDataEntryMSB   = uint8(midi.CCDataEntryMSB)
	ccVolume         = uint8(midi.CCVolume)
	ccPan            = uint8(midi.CCPan)
	ccExpression     = uint8(midi.CCExpression)
	ccDataEntryLSB   = uint8(midi.CCDataEntryLSB)
	ccReverbSend     = uint8(midi.CCReverbSend)
	ccChorusSend     = uint8(midi.CCChorusSend)
	ccSustain        = uint8(midi.CCSustain)
	ccSostenuto      = uint8(midi.CCSostenuto)
	ccNRPNLSB        = uint8(midi.CCNRPNLSB)
	ccNRPNMSB        = uint8(midi.CCNRPNMSB)
	ccRPNLSB         = uint8(midi.CCRPNLSB)
	ccRPNMSB         = uint8(midi.CCRPNMSB)
	ccAllSoundOff    = uint8(midi.CCAllSoundOff)
	ccResetAll       = uint8(midi.CCResetAllControllers)
	ccAllNotesOff    = uint8(midi.CCAllNotesOff)
	ccOmniOff        = uint8(midi.CCOmniOff)
	ccOmniOn         = uint8(midi.CCOmniOn)
	ccMonoOn         = uint8(midi.CCMonoOn)
	ccPolyOn         = uint8(midi.CCPolyOn)
	rpnNull          = 127
	rpnBendRange     = 0
	rpnFineTuning    = 1
	rpnCoarseTuning  = 2
	bendCenter       = 8192
	bendMax          = 16383
	defaultBendRange = 2 // semitones.
)

// keySet is a set of MIDI keys 0 to 127.
type keySet [2]uint64

func (k *keySet) has(key uint8) bool { return k[key>>6]&(1<<(key&63)) != 0 }
func (k *keySet) set(key uint8)      { k[key>>6] |= 1 << (key & 63) }
func (k *keySet) clear(key uint8)    { k[key>>6] &^= 1 << (key & 63) }

// channelState is the MIDI state of one channel. A note is in one of these
// states: down (the key is held), pending (the key is up but a pedal keeps
// the note sounding) or neither (the engine has the note off).
type channelState struct {
	params channelParams // the controller values; bend follows from wheel and range.
	sent   channelParams // the last parameters given to the engine.

	wheel      uint16
	rangeSemis uint8
	rangeCents uint8
	fineTune   uint16 // RPN 1, 14 bits, 8192 for none.
	coarseTune uint8  // RPN 2 MSB, 64 for none.
	rpnMSB     uint8
	rpnLSB     uint8

	bankMSB, bankLSB   uint8 // CC 0 and CC 32, applied at the next program change.
	sustain, sostenuto bool
	down               keySet
	pending            keySet // keys with a deferred note off.
	latched            keySet // keys held by sostenuto.
}

// channelBank is the state of the 16 MIDI channels.
type channelBank [16]channelState

func powerOnState() channelState {
	return channelState{
		params:     defaultChannelParams,
		sent:       defaultChannelParams,
		wheel:      bendCenter,
		rangeSemis: defaultBendRange,
		fineTune:   bendCenter,
		coarseTune: 64,
		rpnMSB:     rpnNull,
		rpnLSB:     rpnNull,
	}
}

func (b *channelBank) reset() {
	for i := range b {
		b[i] = powerOnState()
	}
}

// powerOn returns every channel to its power-on state on a running engine:
// voices cut, controllers and bend range at their defaults, program 0.
func (b *channelBank) powerOn(e engine) {
	for i := range b {
		ch := uint8(i)
		c := &b[i]
		sent := c.sent
		e.soundOff(ch)
		*c = powerOnState()
		c.sent = sent // What the engine holds now; sync sends the defaults.
		c.sync(e, ch)
		e.programChange(ch, 0, 0)
		c.applyPreset(e, ch, nil)
	}
}

// sysex handles one complete system exclusive message.
func (b *channelBank) sysex(e engine, d []byte) {
	if isResetSysEx(d) {
		b.powerOn(e)
	}
}

// isResetSysEx reports whether d turns a General MIDI, General MIDI 2, GS
// or XG device on (reset). The device ID byte is not checked. General MIDI
// System Off (7E id 09 02) is not a reset.
func isResetSysEx(d []byte) bool {
	switch len(d) {
	case 6: // F0 7E id 09 01|03 F7
		return d[1] == 0x7E && d[3] == 0x09 && (d[4] == 0x01 || d[4] == 0x03)
	case 9: // F0 43 1n 4C 00 00 7E 00 F7
		return d[1] == 0x43 && d[2]&0xF0 == 0x10 && bytes.Equal(d[3:8], []byte{0x4C, 0x00, 0x00, 0x7E, 0x00})
	case 11: // F0 41 id 42 12 40 00 7F 00 41 F7
		return d[1] == 0x41 && d[3] == 0x42 && bytes.Equal(d[4:10], []byte{0x12, 0x40, 0x00, 0x7F, 0x00, 0x41})
	}
	return false
}

// bendSemitones converts the 14-bit wheel to semitones. The negative side is
// scaled by 8192 and the positive side by 8191, so the wheel extremes give
// exactly minus and plus the range and the center gives zero.
func (c *channelState) bendSemitones() float64 {
	r := float64(c.rangeSemis) + float64(c.rangeCents)/100
	d := float64(int(c.wheel) - bendCenter)
	if d > 0 {
		return d / (bendMax - bendCenter) * r
	}
	return d / bendCenter * r
}

// tuningSemitones returns the channel tuning of RPN 1 and RPN 2.
//
// [S] MIDI 1.0 Registered Parameter Numbers (names per RP-022): 00 01
// Channel Fine Tuning, 14 bits in units of 100/8192 cents, 00 00 = -100
// cents, 40 00 = A440, 7F 7F = +100 cents; 00 02 Channel Coarse Tuning,
// MSB only in semitones, 00 = -64, 40 = A440, 7F = +63, LSB ignored. The
// table text was checked against secondary copies only (Roland JUNO-D MIDI
// implementation, recordingblogs RPN page). The measured references
// agree: fine 60 00 gives +50 cents in Apple, FluidSynth,
// SpessaSynth and TSF, fine 00 00 gives -100, coarse 42 gives +200 and
// coarse 41 with fine 50 00 gives +125.
func (c *channelState) tuningSemitones() float64 {
	return float64(int(c.coarseTune)-64) + float64(int(c.fineTune)-bendCenter)/bendCenter
}

// sync sends the channel parameters to the engine when they changed.
func (c *channelState) sync(e engine, ch uint8) {
	c.params.bend = c.bendSemitones()
	c.params.wheel = c.wheel
	c.params.tuning = c.tuningSemitones()
	c.params.bendRange = float64(c.rangeSemis) + float64(c.rangeCents)/100
	if c.params != c.sent {
		c.sent = c.params
		e.setChannel(ch, c.params)
	}
}

// noteOn starts a note.
//
// [W] A key struck again while the sustain pedal holds its earlier note
// keeps both: the old note goes on under the pedal and the new one starts.
// Measured renders of a re-struck sustained note:
// FluidSynth, SpessaSynth and TSF get 1.7 dB louder, Apple 6.0 dB; TiMidity
// keeps one voice. The pending bit stays, so that the pedal releases the
// old note (pedalOff while the key is down, noteOff after it went up).
//
// A key that only sostenuto holds does the same, and stays latched, so the
// new note is held at its note off too until sostenuto lifts. [C] for SFZ,
// matching the sforzando render: sforzando 1.982 keeps both notes sounding
// after the second note off with the pedal down (-7.2 dB, two voices);
// sfizz keeps one voice at its held level. [W] for SoundFont and
// DLS: FluidSynth (weight 2), BASSMIDI and Gervill (1 each) sound with two
// voices, TiMidity (1) cuts the old note.
func (c *channelState) noteOn(e engine, ch, key, velocity uint8) {
	if !c.pending.has(key) {
		c.latched.clear(key) // The new note was not down when sostenuto was pressed.
	}
	c.down.set(key)
	e.noteOn(ch, key, velocity)
}

// noteOff releases a key by hand. A pedal defers the release to the pedal.
func (c *channelState) noteOff(e engine, ch, key uint8) {
	wasDown := c.down.has(key)
	c.down.clear(key)
	if wasDown && (c.sustain || c.latched.has(key)) {
		c.pending.set(key)
		e.keyUp(ch, key)
		return
	}
	if c.pending.has(key) {
		return // Already released by hand and held by a pedal.
	}
	e.noteOff(ch, key)
}

// releasePending sends the deferred note offs of keys that no pedal holds.
// A key that was struck again and is down keeps its new note.
func (c *channelState) releasePending(e engine, ch uint8) {
	for key := range uint8(128) {
		if c.pending.has(key) && !c.sustain && !c.latched.has(key) {
			c.pending.clear(key)
			if c.down.has(key) {
				e.pedalOff(ch, key)
			} else {
				e.noteOff(ch, key)
			}
		}
	}
}

func (c *channelState) setSustain(e engine, ch uint8, on bool) {
	if c.sustain == on {
		return
	}
	c.sustain = on
	if !on {
		c.releasePending(e, ch)
	}
}

// setSostenuto presses or lifts the sostenuto pedal. Pressed, it latches
// the keys that are down.
//
// With a bank that sets [Wavetable.SostenutoHoldsSustained] it also latches
// the keys that went up under the sustain pedal and still sound, so they keep
// sounding when sustain lifts first. [C] for SFZ, matching the sforzando
// render: sforzando 1.982 holds such a note at -13.2 dB from sustain up to
// sostenuto up, and sfizz at its held level, 4.3 dB lower; liquidsfz has no
// sostenuto. [U] for SoundFont and DLS, which latch only the keys
// down: FluidSynth and Gervill release the note at sustain up, TiMidity and
// BASSMIDI hold it (weight 2 to 2 with the proposed weights).
func (c *channelState) setSostenuto(e engine, ch uint8, on bool) {
	if c.sostenuto == on {
		return
	}
	c.sostenuto = on
	if on {
		c.latched = c.down
		if s, ok := e.(sostenutoSource); ok && s.sostenutoHoldsSustained(ch) {
			// Sostenuto was up, so every pending key is held by sustain.
			c.latched[0] |= c.pending[0]
			c.latched[1] |= c.pending[1]
		}
		return
	}
	c.latched = keySet{}
	c.releasePending(e, ch)
}

// allNotesOff releases every key that is down, honoring the pedals.
func (c *channelState) allNotesOff(e engine, ch uint8) {
	for key := range uint8(128) {
		if c.down.has(key) {
			c.noteOff(e, ch, key)
		}
	}
}

func (c *channelState) soundOff(e engine, ch uint8) {
	e.soundOff(ch)
	c.down, c.pending, c.latched = keySet{}, keySet{}, keySet{}
}

// resetControllers implements Reset All Controllers.
//
// [S] MMA RP-015, Response to Reset All Controllers (approved 11/98),
// DETAILS list, item by item (paraphrased: the document's notice forbids
// reproducing its text):
//
//   - reset: expression (CC 11) to 127; modulation (CC 1) to 0; the pedals
//     CC 64 to 67 to 0; the NRPN and RPN numbers (CC 98 to 101) to the null
//     value 127; the pitch bender to center; channel pressure to 0; the
//     polyphonic pressure of all notes to 0.
//   - kept: bank select (CC 0 and 32), volume (CC 7), pan (CC 10), the
//     program, the effect controllers (CC 91 to 95), the sound controllers
//     (CC 70 to 79), the channel mode messages (CC 120 to 127) and the
//     values of the registered and non-registered parameters.
//
// So the bend range (RPN 0) and the channel fine and coarse tuning (RPN 1
// and 2) stay; only the parameter number selection returns to null.
//
// RP-015 lets a device either zero every other controller it responds to
// or document its behavior. This is that documentation: every controller
// outside the list above keeps its value. A preset's own start values (SFZ
// set_ccN) for the listed controllers replace the RP-015 values through
// applyPreset.
func (c *channelState) resetControllers(e engine, ch uint8) {
	c.params.modulation = 0
	c.params.expression = 127
	c.params.cc[ccModulation], c.params.cc[ccExpression] = 0, 127
	for cc := ccSustain; cc <= 67; cc++ {
		c.params.cc[cc] = 0
	}
	for cc := ccNRPNLSB; cc <= ccRPNMSB; cc++ {
		c.params.cc[cc] = rpnNull
	}
	c.params.pressure = 0
	e.resetPolyPressure(ch)
	c.wheel = bendCenter
	c.rpnMSB, c.rpnLSB = rpnNull, rpnNull
	c.setSustain(e, ch, false)
	c.setSostenuto(e, ch, false)
	c.applyPreset(e, ch, resetsController)
}

// dataEntry sets the selected RPN from CC 6 (msb) or CC 38.
//
// [S] MIDI 1.0, control change: "When an MSB is received, the receiver
// should set its concept of the LSB to zero." An MSB therefore clears the
// cents of RPN 0 and the low 7 bits of RPN 1. Measured with RPN 0 MSB 2
// after 1/50: FluidSynth 199 cents, SpessaSynth 198,
// as the spec says; Apple and TSF 250 keep the LSB.
func (c *channelState) dataEntry(msb bool, v uint8) {
	if c.rpnMSB != 0 {
		return // Null or an unsupported RPN.
	}
	switch c.rpnLSB {
	case rpnBendRange:
		if msb {
			c.rangeSemis, c.rangeCents = v, 0
		} else {
			c.rangeCents = min(v, 99)
		}
	case rpnFineTuning:
		if msb {
			c.fineTune = uint16(v&127) << 7
		} else {
			c.fineTune = c.fineTune&^127 | uint16(v&127)
		}
	case rpnCoarseTuning:
		if msb {
			c.coarseTune = v & 127
		}
	}
}

func (c *channelState) control(e engine, ch, cc, v uint8) {
	c.params.cc[cc&0x7F] = v
	switch cc {
	case 0:
		c.bankMSB = v
	case 32:
		c.bankLSB = v
	case ccModulation:
		c.params.modulation = v
	case ccVolume:
		c.params.volume = v
	case ccPan:
		c.params.pan = v
	case ccExpression:
		c.params.expression = v
	case ccReverbSend:
		c.params.reverb = v
	case ccChorusSend:
		c.params.chorus = v
	case ccSustain:
		c.setSustain(e, ch, v >= 64)
	case ccSostenuto:
		c.setSostenuto(e, ch, v >= 64)
	case ccRPNMSB:
		c.rpnMSB = v
	case ccRPNLSB:
		c.rpnLSB = v
	case ccNRPNMSB, ccNRPNLSB:
		c.rpnMSB, c.rpnLSB = rpnNull, rpnNull // Data entry now addresses an NRPN.
	case ccDataEntryMSB:
		c.dataEntry(true, v)
	case ccDataEntryLSB:
		c.dataEntry(false, v)
	case ccAllSoundOff:
		c.soundOff(e, ch)
	case ccResetAll:
		c.resetControllers(e, ch)
	case ccAllNotesOff, ccOmniOff, ccOmniOn, ccMonoOn, ccPolyOn:
		c.allNotesOff(e, ch)
	}
	c.sync(e, ch)
}

// apply handles one channel voice message.
func (b *channelBank) apply(e engine, m midi.Message) {
	ch := m.Channel()
	c := &b[ch]
	switch m.Kind() {
	case midi.NoteOn:
		if m.Data2 == 0 {
			c.noteOff(e, ch, m.Data1)
		} else {
			c.noteOn(e, ch, m.Data1, m.Data2)
		}
	case midi.NoteOff:
		c.noteOff(e, ch, m.Data1)
	case midi.ProgramChange:
		e.programChange(ch, uint16(c.bankMSB)<<7|uint16(c.bankLSB), m.Data1)
		c.applyPreset(e, ch, nil)
	case midi.ControlChange:
		c.control(e, ch, m.Data1, m.Data2)
	case midi.ChannelPressure:
		c.params.pressure = m.Data1
		c.sync(e, ch)
	case midi.PolyPressure:
		e.polyPressure(ch, m.Data1, m.Data2)
	case midi.PitchBend:
		c.wheel = uint16(m.Data2)<<7 | uint16(m.Data1)
		c.sync(e, ch)
	}
}
