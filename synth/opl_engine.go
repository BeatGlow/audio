package synth

import (
	"math"

	"github.com/BeatGlow/audio/synth/opl"
)

const (
	oplChannels = 9 // S: YM3812 application manual, nine melodic channels.
	oplDrumChan = 9 // zero-based MIDI channel of General MIDI percussion (S).

	// oplGain scales the chip output so that a full-velocity note stays
	// clear of clipping and a full chip rarely reaches it (C: the
	// references share no level; Chocolate Doom, libADLMIDI and ZMusic play
	// program 14 at velocity 127 at -18.2, -18.6 and -15.3 dBFS).
	oplGain = 2.0

	// oplReleaseFull is the time the slowest non-zero release rate (1)
	// needs to fade an operator out of earshot, measured on the emulation.
	// Each faster rate halves it, down to the floor oplReleaseMin that
	// covers the output filter and resampler tails. Key scaling only speeds
	// the release up, so the bound is conservative. A rate of 0 never decays
	// on the chip; it is bounded like rate 1 (U: no reference sets these).
	oplReleaseFull = 24.0 // seconds.
	oplReleaseMin  = 0.25 // seconds.

	// oplSilence is the chip output level (2^-16 of full scale, about -96
	// dBFS) below which the output counts as silent. When no voice is keyed
	// on and the output stays silent for oplSilenceFrames frames, the
	// releasing voices are finished, whatever time bound they have left (U:
	// no reference sets these).
	oplSilence       = 1.0 / 65536
	oplSilenceFrames = 2048

	// Vibrato from the modulation wheel is a software LFO of oplVibratoHz.
	// The pitch of the sounding notes is retuned every oplVibratoFrames
	// frames, at fixed positions of the output so that the result does not
	// depend on how the render calls are split. CC 1 at 127 swings the
	// pitch by oplVibratoCents up and down, scaled linearly by the value
	// (U: Chocolate Doom ignores CC 1, so no reference sets these).
	oplVibratoHz     = 5.5
	oplVibratoCents  = 50.0
	oplVibratoFrames = 64

	// oplCutSeconds is how long a slot stays allocated after soundOff while
	// its operators fade out at the fastest release rate (U: no reference
	// sets it).
	oplCutSeconds = 0.02
)

type oplGMBank struct{}

func (oplGMBank) newEngine(rateHz int) engine { return newOPLEngine(rateHz) }

type oplState uint8

const (
	oplFree oplState = iota
	oplKeyed
	oplReleasing
)

// oplSlot is one of the nine chip channels.
type oplSlot struct {
	state      oplState
	midi, key  uint8
	stamp      uint64 // note on order when keyed, release order when releasing.
	releaseEnd int64  // frame after which a releasing voice is inaudible.
	release    int64  // frames the voice needs to fade out after key off.
	keyOff     uint8  // register 0xB0 value with key on cleared.
	fnum       uint8  // register 0xA0 value.
	patch      *oplPatch
	velocity   uint8
	pitch      float64 // DMX note before bend and vibrato.
	fixed      bool    // the pitch ignores bend and vibrato.
	up         bool    // the key went up and a pedal holds the voice (keyUp).
}

type oplEngine struct {
	rate     int
	chip     *opl.Output
	voices   [oplChannels]oplSlot
	programs [16]uint8
	params   [16]channelParams
	frame    int64 // frames rendered.
	stamp    uint64
	quiet    int // consecutive silent frames rendered while no voice was keyed.
}

func newOPLEngine(rate int) *oplEngine {
	e := &oplEngine{rate: rate}
	e.reset()
	return e
}

// write sets a register of chip register array 0.
func (e *oplEngine) write(address, value uint8) { e.chip.Write(uint16(address), value) }

func (e *oplEngine) reset() {
	e.chip = opl.NewOutput(opl.YM3812, e.rate)
	// Enable wave select so the GENMIDI waveforms apply (C: without it the
	// chip plays every patch as a sine, as it needs $01 bit 5, S: YM3812
	// application manual, page 9, 3-1-1).
	e.write(0x01, 0x20)
	e.voices = [oplChannels]oplSlot{}
	e.programs = [16]uint8{}
	for i := range e.params {
		e.params[i] = defaultChannelParams
	}
	e.frame, e.stamp, e.quiet = 0, 0, 0
}

// soundOff cuts every note of a channel: the operators get the fastest
// release rate and the key goes off. The slots stay allocated for a few
// milliseconds so that the fade is not cut short by a new note.
func (e *oplEngine) soundOff(channel uint8) {
	channel &= 15
	for i := range e.voices {
		v := &e.voices[i]
		if v.state == oplFree || v.midi != channel {
			continue
		}
		mod, car := oplOperators(i)
		e.write(0x80+mod, v.patch[oplPatchSustain]|15)
		e.write(0x80+car, v.patch[oplPatchSustain+1]|15)
		e.write(0xb0+uint8(i), v.keyOff)
		e.stamp++
		v.state, v.stamp = oplReleasing, e.stamp
		v.releaseEnd = e.frame + int64(math.Ceil(oplCutSeconds*float64(e.rate)))
	}
}

// setChannel stores the parameters of a channel and applies the changes to
// the sounding notes.
func (e *oplEngine) setChannel(channel uint8, p channelParams) {
	channel &= 15
	old := e.params[channel]
	e.params[channel] = p
	for i := range e.voices {
		v := &e.voices[i]
		if v.state == oplFree || v.midi != channel {
			continue
		}
		if p.volume != old.volume || p.expression != old.expression {
			e.writeLevels(i)
		}
		if p.volume != old.volume || p.expression != old.expression || p.pan != old.pan {
			e.applyGain(i)
		}
		if p.bend != old.bend || p.tuning != old.tuning || p.modulation != old.modulation {
			e.retune(i)
		}
	}
}

// oplOperators returns the modulator and carrier register offsets of a slot.
func oplOperators(slot int) (mod, car uint8) {
	return uint8(slot/3*8 + slot%3), uint8(slot/3*8 + slot%3 + 3)
}

// attenuation returns the total level steps to add to the patch levels of a
// voice: velocity, volume and expression. The velocity follows oplVelocitySteps;
// volume and expression are each 40 dB per decade of their value as General
// MIDI has it. The volume is relative to the default of 100, so the default
// controllers give the velocity attenuation alone. A volume above the default
// gives negative steps.
func (e *oplEngine) attenuation(velocity uint8, p channelParams) int {
	db := oplVolumeDB(p.volume) - oplVolumeDB(defaultChannelParams.volume)
	db += oplVolumeDB(p.expression)
	return int(math.Round(oplVelocitySteps(velocity) + db/0.75))
}

// oplVelocitySteps returns the attenuation in level steps (0.75 dB) of a
// velocity relative to velocity 127.
//
// Evidence W (renders of programs 13, 19, 41 and 66): the attenuation in
// dB of velocity 2, 4, 8, 12, 16, 24, 32 and 64 against 127 is
//
//	Chocolate Doom (weight 3): 42.1 41.1 38.9 36.5 34.3 30.5 26.2 13.5
//	libADLMIDI (weight 1):     42.1 41.3 39.1 36.8 34.5 30.8 26.3 13.6
//	ZMusic (weight 1):         39.6 37.5 36.1 34.6 33.2 30.3 26.7 13.6
//
// (program 13; the other three programs agree within 3.5 dB). The curve is
// flat near velocity 1, then falls steeply: DMX has no 40 dB per decade law.
// The formula fits the register steps of Chocolate Doom and libADLMIDI,
// which agree: 57 steps at velocity 1 to 0 at 127, within 1.4 steps (1
// dB).
func oplVelocitySteps(velocity uint8) float64 {
	t := float64(min(velocity, 127)) / 127
	return 57 * (1 - t) * (1 - 0.68*t)
}

// oplVolumeDB returns the attenuation in dB of a volume or expression value.
func oplVolumeDB(v uint8) float64 { return -40 * math.Log10(float64(max(v, 1))/127) }

// writeLevels writes the total levels of a slot from its velocity and the
// volume and expression of its channel.
func (e *oplEngine) writeLevels(slot int) {
	v := &e.voices[slot]
	p := v.patch
	mod, car := oplOperators(slot)
	atten := e.attenuation(v.velocity, e.params[v.midi])
	e.write(0x40+mod, levelWith(p[oplPatchLevel], p[oplPatchFeedback]&1 != 0, atten))
	e.write(0x40+car, levelWith(p[oplPatchLevel+1], true, atten))
}

// applyGain sets the stereo gains of a slot from the pan of its channel. A
// channel with volume or expression 0 is muted.
func (e *oplEngine) applyGain(slot int) {
	p := e.params[e.voices[slot].midi]
	if p.volume == 0 || p.expression == 0 {
		e.chip.SetPan(slot, 0, 0)
		return
	}
	l, r := oplPanGains(p.pan)
	e.chip.SetPan(slot, l, r)
}

// oplPanGains returns the left and right gains of a MIDI pan position with
// a constant power law, normalized so that the center, 64, gives 1 on both
// sides.
func oplPanGains(pan uint8) (left, right float32) {
	pan &= 127
	switch pan {
	case 0:
		return float32(1 / math.Cos(64.0/127*math.Pi/2)), 0
	case 64:
		return 1, 1
	case 127:
		return 0, float32(1 / math.Sin(64.0/127*math.Pi/2))
	}
	angle := float64(pan) / 127 * math.Pi / 2
	center := 64.0 / 127 * math.Pi / 2
	return float32(math.Cos(angle) / math.Cos(center)), float32(math.Sin(angle) / math.Sin(center))
}

// vibrato returns the pitch offset in semitones that the modulation wheel
// of p adds at the given frame.
func (e *oplEngine) vibrato(p channelParams, frame int64) float64 {
	if p.modulation == 0 {
		return 0
	}
	depth := oplVibratoCents / 100 * float64(p.modulation) / 127
	return depth * math.Sin(2*math.Pi*oplVibratoHz*float64(frame)/float64(e.rate))
}

// retune writes the frequency of a slot from its note and the bend, tuning
// and vibrato of its channel. Fixed-note instruments follow the bend like
// any other voice (W: Chocolate Doom, libADLMIDI and ZMusic, weights 3, 1,
// 1; the full wheel spans 4 semitones in all three) and the channel tuning,
// but ignore the modulation wheel.
// The key bit follows the state of the slot.
func (e *oplEngine) retune(slot int) {
	v := &e.voices[slot]
	p := e.params[v.midi]
	vibrato := 0.0
	if !v.fixed {
		vibrato = e.vibrato(p, e.frame)
	}
	// A wild bend must not break the frequency math: keep the note inside
	// the range that oplFoldNote folds into.
	pitch := min(max(v.pitch+p.bend+p.tuning+vibrato, 0), 95)
	block, fnum := oplFrequency(pitch)
	high := block<<2 | uint8(fnum>>8)
	if uint8(fnum) == v.fnum && high == v.keyOff {
		return
	}
	v.fnum, v.keyOff = uint8(fnum), high
	e.write(0xa0+uint8(slot), v.fnum)
	if v.state == oplKeyed {
		high |= 0x20
	}
	e.write(0xb0+uint8(slot), high)
}

func (e *oplEngine) programChange(channel uint8, _ uint16, program uint8) {
	e.programs[channel&15] = program & 127
}

func (e *oplEngine) instrument(channel, key uint8) *oplInstrument {
	if channel == oplDrumChan {
		if key < oplGMFirstDrum || int(key-oplGMFirstDrum) >= len(oplGMDrums) {
			return nil
		}
		return &oplGMDrums[key-oplGMFirstDrum]
	}
	return &oplGMPrograms[e.programs[channel&15]]
}

func (e *oplEngine) noteOn(channel, key, velocity uint8) {
	ins := e.instrument(channel, key)
	if ins == nil {
		return
	}
	n := 1
	if ins.twoVoice {
		n = 2
	}
	e.expire()
	e.stamp++
	taken := -1
	for i := range n {
		slot := e.allocate(taken)
		taken = slot
		vp := &ins.voices[i]
		// A fixed instrument plays its own note and ignores the voice
		// offset; others play the key moved by the offset. Notes are in
		// the DMX convention, one octave above MIDI.
		note := int(key) + int(vp.noteOffset)
		if ins.fixed {
			note = int(ins.note)
		}
		pitch := float64(oplFoldNote(note))
		if i == 1 {
			pitch += float64(ins.tune) / 64
		}
		e.start(slot, channel, key, vp, pitch, velocity, ins.fixed)
	}
}

// expire frees the releasing voices that have faded out.
func (e *oplEngine) expire() {
	for i := range e.voices {
		if v := &e.voices[i]; v.state == oplReleasing && v.releaseEnd <= e.frame {
			v.state = oplFree
		}
	}
}

// allocate picks a free voice, else the one released longest ago, else the
// oldest keyed one. The voice except is skipped.
func (e *oplEngine) allocate(except int) int {
	best, rank := -1, 0
	for i := range e.voices {
		if i == except {
			continue
		}
		v := &e.voices[i]
		r := 3
		switch v.state {
		case oplFree:
			return i
		case oplReleasing:
			r = 2
		}
		if best < 0 || r < rank || r == rank && v.stamp < e.voices[best].stamp {
			best, rank = i, r
		}
	}
	return best
}

func (e *oplEngine) start(slot int, channel, key uint8, vp *oplVoicePatch, pitch float64, velocity uint8, fixed bool) {
	mod, car := oplOperators(slot)
	ch := uint8(slot)
	p := &vp.patch
	e.write(0xb0+ch, 0)
	e.write(0x20+mod, p[oplPatchCharacter])
	e.write(0x20+car, p[oplPatchCharacter+1])
	atten := e.attenuation(velocity, e.params[channel&15])
	e.write(0x40+mod, levelWith(p[oplPatchLevel], p[oplPatchFeedback]&1 != 0, atten))
	e.write(0x40+car, levelWith(p[oplPatchLevel+1], true, atten))
	e.write(0x60+mod, p[oplPatchAttack])
	e.write(0x60+car, p[oplPatchAttack+1])
	e.write(0x80+mod, p[oplPatchSustain])
	e.write(0x80+car, p[oplPatchSustain+1])
	e.write(0xe0+mod, p[oplPatchWave])
	e.write(0xe0+car, p[oplPatchWave+1])
	e.write(0xc0+ch, p[oplPatchFeedback])
	e.voices[slot] = oplSlot{
		state: oplKeyed, midi: channel, key: key, stamp: e.stamp,
		release: oplReleaseFrames(p, e.rate),
		patch:   p, velocity: velocity, pitch: pitch, fixed: fixed,
		// Impossible values force the first retune to write the registers.
		fnum: 0, keyOff: 0xff,
	}
	e.applyGain(slot)
	e.retune(slot)
}

func (e *oplEngine) noteOff(channel, key uint8) { e.keyOff(channel, key, false) }

// keyUp marks the voices of a key that went up under a pedal. They keep
// sounding, also when the key is struck again, until the pedal lets go.
func (e *oplEngine) keyUp(channel, key uint8) {
	for i := range e.voices {
		if v := &e.voices[i]; v.state == oplKeyed && v.midi == channel && v.key == key {
			v.up = true
		}
	}
}

// pedalOff keys off the voices of a key that went up under a pedal and
// leaves the voice of the note that struck the key again.
func (e *oplEngine) pedalOff(channel, key uint8) { e.keyOff(channel, key, true) }

// keyOff releases the keyed voices of a key, with upOnly only those that
// keyUp marked.
func (e *oplEngine) keyOff(channel, key uint8, upOnly bool) {
	var released bool
	for i := range e.voices {
		v := &e.voices[i]
		if v.state != oplKeyed || v.midi != channel || v.key != key || upOnly && !v.up {
			continue
		}
		if !released {
			released = true
			e.stamp++
		}
		e.write(0xb0+uint8(i), v.keyOff)
		v.state, v.stamp = oplReleasing, e.stamp
		v.releaseEnd = e.frame + v.release
	}
}

func (e *oplEngine) active() bool {
	for i := range e.voices {
		switch v := &e.voices[i]; {
		case v.state == oplKeyed:
			return true
		case v.state == oplReleasing && v.releaseEnd > e.frame:
			return true
		}
	}
	return false
}

func (e *oplEngine) render(left, right []float32) {
	keyed := e.keyed()
	for pos := 0; pos < len(left); {
		if e.frame%oplVibratoFrames == 0 {
			e.tickVibrato()
		}
		n := min(len(left)-pos, oplVibratoFrames-int(e.frame%oplVibratoFrames))
		for i := pos; i < pos+n; i++ {
			l, r := e.chip.RenderFrame()
			left[i], right[i] = l*oplGain, r*oplGain
			switch {
			case keyed || l >= oplSilence || l <= -oplSilence || r >= oplSilence || r <= -oplSilence:
				e.quiet = 0
			case e.quiet < oplSilenceFrames:
				e.quiet++
			}
		}
		e.frame += int64(n)
		pos += n
	}
	if e.quiet >= oplSilenceFrames {
		e.finishReleasing()
	}
}

// tickVibrato retunes the keyed voices of the channels that have vibrato.
func (e *oplEngine) tickVibrato() {
	for i := range e.voices {
		if v := &e.voices[i]; v.state == oplKeyed && !v.fixed && e.params[v.midi].modulation != 0 {
			e.retune(i)
		}
	}
}

// keyed reports whether any voice is keyed on.
func (e *oplEngine) keyed() bool {
	for i := range e.voices {
		if e.voices[i].state == oplKeyed {
			return true
		}
	}
	return false
}

// finishReleasing frees every releasing voice.
func (e *oplEngine) finishReleasing() {
	for i := range e.voices {
		if v := &e.voices[i]; v.state == oplReleasing {
			v.state = oplFree
		}
	}
}

// oplReleaseFrames bounds the frames a patch needs to fade out. The slowest
// release rate of the operators that reach the output decides.
func oplReleaseFrames(p *oplPatch, rate int) int64 {
	rel := max(p[oplPatchSustain+1]&15, 1)
	if p[oplPatchFeedback]&1 != 0 {
		rel = min(rel, max(p[oplPatchSustain]&15, 1))
	}
	seconds := max(oplReleaseFull/float64(uint(1)<<(rel-1)), oplReleaseMin)
	return int64(math.Ceil(seconds*float64(rate))) + 1
}

// levelWith adds atten steps to the total level of a 0x40 register value
// when apply is set and clamps it to 0 to 63, keeping the key scale bits.
func levelWith(reg uint8, apply bool, atten int) uint8 {
	if !apply {
		return reg
	}
	return reg&0xc0 | uint8(max(min(int(reg&63)+atten, 63), 0))
}

// oplFoldNote moves a note by whole octaves into 0 to 95.
func oplFoldNote(note int) int {
	for note < 0 {
		note += 12
	}
	for note > 95 {
		note -= 12
	}
	return note
}

// oplFrequency returns the block and F-number of a DMX note, which may be
// fractional. DMX notes lie one octave above MIDI keys: note 0 is C0 at
// 16.35 Hz, so the frequency is that of the equal-tempered note note+12
// with MIDI note 69 at 440 Hz.
func oplFrequency(note float64) (block uint8, fnum int) {
	hz := 440 * math.Exp2((note+12-69)/12)
	for block = 0; block < 7; block++ {
		if fnum = int(math.Round(hz * math.Exp2(float64(20-int(block))) / 49716)); fnum < 1024 {
			return block, max(fnum, 1)
		}
	}
	fnum = int(math.Round(hz * math.Exp2(13) / 49716))
	return 7, max(min(fnum, 1023), 1)
}

// polyPressure is ignored: the OPL voices have no pressure response.
func (e *oplEngine) polyPressure(channel, key, value uint8) {}

func (e *oplEngine) resetPolyPressure(uint8) {}
