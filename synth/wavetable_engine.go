package synth

import (
	"math"
	"runtime"
)

// Engine constants of the wavetable synth.
const (
	// wtMaxVoices is the polyphony limit: voices, not notes. A note on a
	// layered region set uses one voice per region.
	wtMaxVoices = 128
	// wtControl is the control period in frames. Envelopes, LFOs, the
	// filter and the channel controls are evaluated every wtControl frames
	// at frames that are multiples of wtControl counted from the first frame
	// the engine renders, so that the output does not depend on how the
	// render calls are split. Between evaluations the voice gains, the pitch
	// and the filter coefficients ramp linearly, which avoids zipper noise.
	wtControl = 64
	// wtCutSeconds is the release time of a voice that is cut by an
	// exclusive class or by soundOff.
	wtCutSeconds = 0.005
	// wtMasterGain is the gain of the whole mix, -9.9 dB. The voice levels
	// follow SoundFont 2.04 attenuation, in which a sample normalized to
	// full scale at velocity 127 is at 0 dB, so a song of many voices
	// reaches well past full scale. FluidSynth scales its mix by synth.gain
	// 0.2; 0.32 is 4 dB above that. With FluidR3_GM a dense rock song
	// (Weezer, Buddy Holly) then peaks at about -3.5 dBFS with an RMS level
	// of -25 dBFS, and a forte piano note (velocity 100, volume 100) sits
	// near -24 dBFS. A denser song can still reach full scale; the sink
	// then clips. U: the banks that use it, such as DLS and GUS, have no
	// reference level; SF2 and SFZ set their own Wavetable.Gain.
	wtMasterGain = 0.32
	// wtStealFade is the fade time in seconds of a voice that is stolen.
	wtStealFade = 0.002
	// wtFadeSlots is the number of stolen voices that can fade at once.
	// The fade is 2 ms, so more than this many steals in that time cut the
	// oldest fade short.
	wtFadeSlots = 32
	// wtDrumChannel is the zero-based MIDI channel of percussion.
	wtDrumChannel = 9
)

// newEngine makes a *Wavetable a [Bank].
func (w *Wavetable) newEngine(rateHz int) engine { return newWavetableEngine(w, rateHz) }

// wtEngine is the wavetable engine: it plays the voices of a [Wavetable].
//
// Level conventions: a sample of full scale played at velocity 127, channel
// volume 127 and expression 127, without region attenuation, leaves the
// voice at amplitude 1, and the engine scales the mix by Wavetable.Gain, or
// wtMasterGain when that is 0. The pan law is constant power, left = cos(a) and
// right = sin(a) with a from 0 (hard left) to pi/2 (hard right), so a
// centered voice is at 1/sqrt(2) (-3 dB) in each channel and a hard panned
// voice is at full level in one channel. The channel volume and expression
// and the velocity follow the SoundFont 2.04 default modulators with the
// concave curve (section 8.4): their amplitude is (value/127) squared, down
// to the 960 cB (96 dB) limit.
type wtEngine struct {
	wt   *Wavetable
	rate float64

	lookup   map[uint32]int // bank<<8|program to preset index; first preset wins.
	firstOf  map[uint16]int // bank to the preset with the lowest program.
	presets  [16]int        // preset index per channel, -1 for silence.
	params   [16]channelParams
	voices   [wtMaxVoices]wtVoice
	fades    [wtFadeSlots]wtVoice // stolen voices that fade out.
	gain     float32              // master gain of the mix, Wavetable.Gain or wtMasterGain.
	nextFade int
	fx       *wtEffects // reverb and chorus.
	pos      int64      // frames rendered.
	stamp    uint64

	pairFilters bool // paired filter render, wtPairFilters unless a test sets it.

	// Region selection state, see wavetable_select.go.
	sel     []wtPresetSel // per preset.
	chanSel [16]wtChannelSel
	play    []bool // per region of the preset in noteOn: starts a voice.
	rng     uint64
	pending []wtPending // delayed notes, see wavetable_delay.go.
}

func newWavetableEngine(w *Wavetable, rateHz int) *wtEngine {
	e := &wtEngine{
		wt:      w,
		rate:    float64(rateHz),
		lookup:  make(map[uint32]int, len(w.Presets)),
		firstOf: make(map[uint16]int),
		gain:    wtMasterGain,
		fx:      newWTEffects(float64(rateHz)),
	}
	e.pairFilters = wtPairFilters
	if w.Gain > 0 {
		e.gain = float32(w.Gain)
	}
	for i := range w.Presets {
		p := &w.Presets[i]
		k := presetKey(p.Bank, p.Program)
		if _, ok := e.lookup[k]; !ok {
			e.lookup[k] = i
		}
		if j, ok := e.firstOf[p.Bank]; !ok || p.Program < w.Presets[j].Program {
			e.firstOf[p.Bank] = i
		}
	}
	e.initSelect()
	e.reset()
	return e
}

func presetKey(bank uint16, program uint8) uint32 { return uint32(bank)<<8 | uint32(program) }

// resolve finds the preset of a channel. bank is the MIDI bank select value,
// MSB times 128 plus LSB. Preset.Bank holds the SoundFont bank number, so a
// melodic channel uses the MSB as that number (General MIDI and GS practice,
// FluidSynth's default bank select mode) and the LSB only counts when a
// preset exists at exactly MSB*128+LSB with a non-zero MSB and LSB. With MSB
// 0, MSB*128+LSB is a number of the MSB key space, so the LSB alone never
// selects another bank: [W] MSB 0 LSB 1 stays on bank 0 in Apple, FluidSynth,
// SpessaSynth and TiMidity (SF2 weight 5, DLS weight 4); TSF (weight 1) takes
// bank 1. Melodic channels look for that bank and program, then bank 0 with
// the program, then the first preset of the bank, then the first preset of
// bank 0, so a one-preset bank plays on every melodic channel. Channel 10
// (index 9) plays the percussion bank, whatever the bank select, with the
// program as the kit number: kit 0 replaces a missing kit, then the first
// kit. -1 means silence. The percussion bank 128 cannot be reached by bank
// select on a melodic channel, as the MSB is at most 127.
func (e *wtEngine) resolve(channel uint8, bank uint16, program uint8) int {
	if channel == wtDrumChannel {
		if i, ok := e.lookup[presetKey(DrumBank, program)]; ok {
			return i
		}
		if i, ok := e.lookup[presetKey(DrumBank, 0)]; ok {
			return i
		}
		if i, ok := e.firstOf[DrumBank]; ok {
			return i
		}
		return -1
	}
	if bank&127 != 0 && bank>>7 != 0 {
		if i, ok := e.lookup[presetKey(bank, program)]; ok {
			return i
		}
	}
	msb := bank >> 7
	if i, ok := e.lookup[presetKey(msb, program)]; ok {
		return i
	}
	if i, ok := e.lookup[presetKey(0, program)]; ok {
		return i
	}
	if i, ok := e.firstOf[msb]; ok {
		return i
	}
	if i, ok := e.firstOf[0]; ok {
		return i
	}
	return -1
}

func (e *wtEngine) reset() {
	for i := range e.voices {
		e.voices[i] = wtVoice{}
	}
	for i := range e.fades {
		e.fades[i] = wtVoice{}
	}
	for i := range e.params {
		e.params[i] = defaultChannelParams
		e.presets[i] = e.resolve(uint8(i), 0, 0)
		e.resetSelect(uint8(i))
	}
	e.pos, e.stamp = 0, 0
	e.rng = wtRandSeed
	e.pending = e.pending[:0]
	e.fx.reset()
}

// programChange selects the preset of a channel. bank is MSB*128+LSB of the
// bank select; see resolve for how it maps onto Preset.Bank.
func (e *wtEngine) programChange(channel uint8, bank uint16, program uint8) {
	channel &= 15
	e.presets[channel] = e.resolve(channel, bank, program)
	e.resetSelect(channel)
}

func (e *wtEngine) setChannel(channel uint8, p channelParams) { e.params[channel&15] = p }

func (e *wtEngine) active() bool {
	if e.fx.on || len(e.pending) > 0 {
		return true
	}
	for i := range e.voices {
		if e.voices[i].used {
			return true
		}
	}
	for i := range e.fades {
		if e.fades[i].used {
			return true
		}
	}
	return false
}

func (e *wtEngine) noteOff(channel, key uint8) {
	channel &= 15
	e.offPending(channel, key, false)
	for i := range e.voices {
		v := &e.voices[i]
		if v.used && v.keyed && !v.oneShot && v.channel == channel && v.key == key {
			v.release(e.pos, 0)
		}
	}
	if pi := e.presets[channel]; pi >= 0 {
		e.startRelease(channel, pi, key)
	}
}

// pedalOff releases the voices of a key that went up under a pedal, and
// leaves the voices of the note that struck the key again. The release
// triggers of the released notes start now (see noteOn).
func (e *wtEngine) pedalOff(channel, key uint8) {
	channel &= 15
	e.offPending(channel, key, true)
	for i := range e.voices {
		v := &e.voices[i]
		if v.used && v.keyed && v.up && !v.oneShot && v.channel == channel && v.key == key {
			v.release(e.pos, 0)
		}
	}
	if pi := e.presets[channel]; pi >= 0 {
		e.releaseEarlier(channel, pi, key&127)
	}
}

// soundOff cuts the voices of a channel with a short fade of wtCutSeconds,
// which avoids a click.
func (e *wtEngine) soundOff(channel uint8) {
	channel &= 15
	e.dropPending(channel, -1)
	e.chanSel[channel].earlier = e.chanSel[channel].earlier[:0]
	for i := range e.voices {
		v := &e.voices[i]
		if v.used && v.channel == channel {
			v.release(e.pos, wtCutSeconds)
		}
	}
}

func (e *wtEngine) noteOn(channel, key, velocity uint8) {
	channel &= 15
	pi := e.presets[channel]
	if pi < 0 || velocity == 0 {
		return
	}
	preset := &e.wt.Presets[pi]
	// A retriggered key keeps the old voices, which release; those that a
	// pedal holds after their key went up go on sounding (see
	// channelState.noteOn).
	//
	// [W] The TriggerRelease regions of that earlier note start when the
	// pedal releases it, one set per struck note, and not at the new note
	// on: sforzando 1.982 plays nothing at the re-strike and two release
	// samples at pedal up (-7.2 dB, two coherent triggers); liquidsfz
	// measures -164.4 and -7.2 dB, and sfizz -11.5 dB at pedal up with its
	// 4.3 dB lower level.
	for i := range e.voices {
		v := &e.voices[i]
		if v.used && v.keyed && !v.up && !v.oneShot && v.channel == channel && v.key == key {
			v.release(e.pos, 0)
		}
	}
	if keyBit(&e.chanSel[channel].keyUp, key) {
		e.deferRelease(channel, key)
	}
	e.selectNoteOn(channel, pi, key, velocity)
	// Exclusive classes cut first, so that layers of one note do not cut each
	// other.
	for ri := range preset.Regions {
		r := &preset.Regions[ri]
		if r.ExclusiveClass == 0 || !e.play[ri] {
			continue
		}
		for i := range e.voices {
			v := &e.voices[i]
			if v.used && v.channel == channel && v.class == r.ExclusiveClass {
				v.cutOff(e.pos)
			}
		}
	}
	fresh := e.stamp + 1 // voices of this note are never stolen by it.
	for ri := range preset.Regions {
		r := &preset.Regions[ri]
		if !e.play[ri] || r.Sample < 0 || r.Sample >= len(e.wt.Samples) {
			continue
		}
		s := &e.wt.Samples[r.Sample]
		if len(s.Data) == 0 {
			continue
		}
		d := e.drawNote(r, key, velocity, channel)
		if d.delay > 0 {
			e.deferNote(r, s, channel, key, velocity, d)
			continue
		}
		e.startVoices(r, s, channel, key, velocity, d, fresh, 0)
	}
}

func regionMatches(r *Region, key, velocity uint8) bool {
	return key >= r.KeyLo && key <= r.KeyHi && velocity >= r.VelLo && velocity <= r.VelHi
}

// allocVoice returns a free voice, stealing when all are in use. fresh is
// the stamp of the first voice of the running note on; voices from it on are
// never stolen, and nil means that nothing can be. A released voice goes
// first, the oldest of them; then a held voice past its attack, the
// quietest by target level; a voice still in its attack goes last. The
// stolen voice moves to a fade slot and fades out in wtStealFade seconds
// while the new note takes its place.
func (e *wtEngine) allocVoice(fresh uint64) *wtVoice {
	for i := range e.voices {
		if !e.voices[i].used {
			return &e.voices[i]
		}
	}
	best := -1
	for i := range e.voices {
		v := &e.voices[i]
		if v.stamp >= fresh {
			continue
		}
		if best < 0 || betterVictim(v, &e.voices[best], e.pos) {
			best = i
		}
	}
	if best < 0 {
		return nil
	}
	f := &e.fades[e.nextFade]
	e.nextFade = (e.nextFade + 1) % wtFadeSlots
	*f = e.voices[best]
	f.release(e.pos, wtStealFade)
	e.stealMate(best)
	return &e.voices[best]
}

// render mixes the voices into left and right. Voices with a send also
// feed the mono reverb and chorus buses (see wtVoice.render); each control
// period the buses run through the effects and the stereo returns are
// added to the mix, before the master gain. While no voice sends and the
// effect tails have died out, the effects are not run.
func (e *wtEngine) render(left, right []float32) {
	clear(left)
	clear(right)
	outL, outR := left, right
	for len(left) > 0 {
		e.startDue()
		phase := int(e.pos % wtControl)
		if phase == 0 {
			for i := range e.voices {
				v := &e.voices[i]
				if v.used && !v.tick(&e.params[v.channel], e.pos) {
					v.used = false
				}
			}
			for i := range e.fades {
				v := &e.fades[i]
				if v.used && !v.tick(&e.params[v.channel], e.pos) {
					v.used = false
				}
			}
		}
		n := e.untilDue(min(len(left), wtControl-phase))
		sending := false
		sending = e.renderVoices(e.voices[:], sending, left[:n], right[:n])
		sending = e.renderVoices(e.fades[:], sending, left[:n], right[:n])
		if sending || e.fx.on {
			if !sending {
				e.fx.clearBuses(n)
			}
			e.fx.run(left[:n], right[:n], sending)
		}
		e.pos += int64(n)
		left, right = left[n:], right[n:]
	}
	if e.gain != 1 {
		for i := range outL {
			outL[i] *= e.gain
			outR[i] *= e.gain
		}
	}
}

// voiceCount returns the number of voices in use, not counting the stolen
// voices that are fading out.
func (e *wtEngine) voiceCount() int {
	n := 0
	for i := range e.voices {
		if e.voices[i].used {
			n++
		}
	}
	return n
}

const (
	absCentsBase = 8.175798915643707 // Hz at 0 absolute cents.
	// wtOpenCutoffCents is where a swept open filter starts, about 20 kHz.
	wtOpenCutoffCents = 13500
	ln10over20        = math.Ln10 / 20
)

func centsToRatio(c float64) float64 { return math.Exp2(c / 1200) }

// renderVoices adds the used voices in vs to left and right, in order. It
// reports whether any voice has sent to the effect buses, starting from
// sending. Two filtering voices that follow each other render together so
// that their filter chains overlap; the sums keep the order of vs.
// wtPairFilters turns on the paired filter render. On amd64 (Ryzen 9 7900)
// it renders 23 to 28 percent faster; on arm64 (Apple M2) it is about 12
// percent slower, so it is off there. Both paths give the same output.
const wtPairFilters = runtime.GOARCH == "amd64"

func (e *wtEngine) renderVoices(vs []wtVoice, sending bool, left, right []float32) bool {
	n := len(left)
	rev, cho := e.fx.revBus[:n], e.fx.choBus[:n]
	var pend *wtVoice
	for i := range vs {
		v := &vs[i]
		if !v.used {
			continue
		}
		if !sending && v.sending() {
			sending = true
			e.fx.clearBuses(n)
		}
		if v.filtering && e.pairFilters && v.eq == nil && v.f2 == nil && v.f1x == nil {
			if pend == nil {
				pend = v
				continue
			}
			okA, okB := renderPair(pend, v, left, right, rev, cho)
			pend.used, v.used = okA, okB
			pend = nil
			continue
		}
		if pend != nil {
			pend.used = pend.render(left, right, rev, cho)
			pend = nil
		}
		v.used = v.render(left, right, rev, cho)
	}
	if pend != nil {
		pend.used = pend.render(left, right, rev, cho)
	}
	return sending
}
