package dls

import (
	"math"

	"github.com/BeatGlow/audio/synth"
)

// Connection sources, DLS Level 1 section 2.10 and Level 2 section 1.14.
const (
	srcNone     = 0x0000
	srcLFO      = 0x0001
	srcVelocity = 0x0002
	srcKey      = 0x0003
	srcEG1      = 0x0004
	srcEG2      = 0x0005
	srcVibrato  = 0x0009
)

// Connection destinations.
const (
	dstNone      = 0x0000
	dstGain      = 0x0001 // attenuation, positive is quieter.
	dstPitch     = 0x0003
	dstPan       = 0x0004
	dstChorus    = 0x0080
	dstReverb    = 0x0081
	dstLFOFreq   = 0x0104
	dstLFODelay  = 0x0105
	dstVibFreq   = 0x0114
	dstVibDelay  = 0x0115
	dstEG1Attack = 0x0206
	dstEG1Decay  = 0x0207
	dstEG1Rel    = 0x0209
	dstEG1Sus    = 0x020a
	dstEG1Delay  = 0x020b
	dstEG1Hold   = 0x020c
	dstEG2Attack = 0x030a
	dstEG2Decay  = 0x030b
	dstEG2Rel    = 0x030d
	dstEG2Sus    = 0x030e
	dstEG2Delay  = 0x030f
	dstEG2Hold   = 0x0310
	dstCutoff    = 0x0500
	dstQ         = 0x0501
)

// Bits of usTransform (DLS Level 2.2, section 1.6): the output transform in
// bits 0 to 3; the control transform in bits 4 to 7 with its invert flag in
// bit 8 and bipolar flag in bit 9; the source transform in bits 10 to 13 with
// its invert flag in bit 14 and bipolar flag in bit 15.
const (
	transOutput  = 0x000f
	transSource  = 0x3c00
	transInvert  = 1 << 14
	transBipolar = 1 << 15
)

// noTime is the lScale value that stands for no time at all.
const noTime = math.MinInt32

// conn is one connection block of an art1 or art2 chunk.
type conn struct {
	src, ctl, dst, trans uint16
	scale                int32
}

// key identifies a connection for overriding: a region connection replaces an
// instrument connection with the same source, control and destination.
func (c conn) key() [3]uint16 { return [3]uint16{c.src, c.ctl, c.dst} }

// fixed reports whether c is one of the connections that become a fixed
// Region field. Everything else is a modulator candidate, see [convert].
func fixed(c conn) bool {
	if c.ctl != 0 {
		return false
	}
	if c.src != srcNone && c.trans&(transOutput|transSource) != 0 {
		// Concave, convex and switch curves are not linear.
		return false
	}
	switch c.src {
	case srcNone:
		switch c.dst {
		case dstGain, dstPitch, dstPan, dstChorus, dstReverb, dstLFOFreq, dstLFODelay,
			dstVibFreq, dstVibDelay, dstEG1Attack, dstEG1Decay, dstEG1Rel, dstEG1Sus,
			dstEG1Delay, dstEG1Hold, dstEG2Attack, dstEG2Decay, dstEG2Rel, dstEG2Sus,
			dstEG2Delay, dstEG2Hold, dstCutoff, dstQ:
			return true
		}
	case srcLFO:
		switch c.dst {
		case dstPitch, dstGain, dstCutoff:
			return true
		}
	case srcVibrato:
		return c.dst == dstPitch
	case srcEG2:
		switch c.dst {
		case dstPitch, dstCutoff:
			return true
		}
	case srcKey:
		switch c.dst {
		case dstPitch, dstEG1Hold, dstEG1Decay, dstEG2Hold, dstEG2Decay:
			return true
		}
	}
	return false
}

// classify decides what to do with a connection. keep means the converter
// uses it, as a fixed field or as modulators. Neither keep nor ignored means
// it has no effect; ignored counts it as not applied.
func classify(c conn) (keep, ignored bool) {
	if c.dst == dstNone {
		return false, false
	}
	if fixed(c) {
		return true, false
	}
	if _, ok := convert(c); ok {
		return true, false
	}
	return false, true
}

// add puts c in the list, replacing a connection with the same key.
func add(list []conn, c conn) []conn {
	for i := range list {
		if list[i].key() == c.key() {
			list[i] = c
			return list
		}
	}
	return append(list, c)
}

// merge combines instrument and region connections; a region connection
// overrides an instrument connection with the same key.
func merge(inst, rgn []conn) []conn {
	out := make([]conn, 0, len(inst)+len(rgn))
	for _, c := range inst {
		out = add(out, c)
	}
	for _, c := range rgn {
		out = add(out, c)
	}
	return out
}

// Default values of section "Default connections", in the units of the
// connection scale before division by 65536.
var (
	defaultLFOFreq  = 1200 * math.Log2(5/absBase) // 5 Hz.
	defaultLFODelay = 1200 * math.Log2(0.01)      // 10 ms.
)

// absBase is the frequency of absolute pitch cents 0, MIDI note 0.
const absBase = 8.175798915643707

// Clamps, as in the SoundFont 2 generator ranges.
const (
	maxTimeCents = 8000
	minLFOFreq   = -16000
	maxLFOFreq   = 4500
	minCutoff    = 1500
	openCutoff   = 13500 // absolute cents at 20 kHz and above, as in sf2.
	maxQ         = 96
)

// egSustainRange is the range of the volume envelope in dB, 96 for DLS.
const egSustainRange = 96

// engineRange is the range the engine uses for the decay and release times
// of the volume envelope: a time is for this many dB.
const engineRange = 100

// acc accumulates the connections of a region. Fields named for a pair, such
// as lfoPitch, hold the scale of a source to destination connection; the
// others hold the constant part of a destination.
type acc struct {
	pitch, atten, pan, q float64
	cutoff               float64
	cutoffSet            bool
	eg1, eg2             [5]float64 // delay, attack, hold, decay, release in time cents.
	sus1, sus2           float64    // in 0.1 percent.
	lfoFreq, lfoDelay    float64
	vibFreq, vibDelay    float64
	chorus, reverb       float64

	lfoPitch, lfoAtten, lfoCutoff float64
	vibPitch                      float64
	eg2Pitch, eg2Cutoff           float64
	keyPitch                      float64
	keyHold1, keyDecay1           float64
	keyHold2, keyDecay2           float64
	keyPitchSet                   bool
}

// EG array indexes.
const (
	egDelay = iota
	egAttack
	egHold
	egDecay
	egRelease
)

func newAcc() *acc {
	a := &acc{
		sus1: 1000, sus2: 1000,
		lfoFreq: defaultLFOFreq, lfoDelay: defaultLFODelay,
		vibFreq: defaultLFOFreq, vibDelay: defaultLFODelay,
	}
	for i := range a.eg1 {
		a.eg1[i], a.eg2[i] = math.Inf(-1), math.Inf(-1)
	}
	return a
}

// srcMap returns g and o such that the source contributes scale*(g*x+o) for
// a source output x. The velocity, key number and envelope sources are
// unipolar, 0 to 1; the LFOs are bipolar, -1 to 1, whatever the polarity
// flag says. The bipolar flag maps a unipolar source onto -1 to 1 and the
// invert flag reverses the source.
func srcMap(src, trans uint16) (g, o float64) {
	invert := trans&transInvert != 0
	if src == srcLFO || src == srcVibrato {
		if invert {
			return -1, 0
		}
		return 1, 0
	}
	g, o = 1, 0
	bipolar := trans&transBipolar != 0
	if bipolar {
		g, o = 2, -1
	}
	if invert {
		if bipolar {
			g, o = -g, -o
		} else {
			g, o = -1, 1
		}
	}
	return g, o
}

// add applies a kept connection.
func (a *acc) add(c conn) {
	s := float64(c.scale) / 65536
	if c.src == srcNone {
		a.constant(c, s)
		return
	}
	g, o := srcMap(c.src, c.trans)
	switch c.src {
	case srcLFO:
		switch c.dst {
		case dstPitch:
			a.lfoPitch += s * g
		case dstGain:
			a.lfoAtten += float64(c.scale) / 655360 * g
		case dstCutoff:
			a.lfoCutoff += s * g
		}
	case srcVibrato:
		a.vibPitch += s * g
	case srcEG2:
		switch c.dst {
		case dstPitch:
			a.eg2Pitch += s * g
			a.pitch += s * o
		case dstCutoff:
			a.eg2Cutoff += s * g
			a.cutoff += s * o
		}
	case srcKey:
		// The key number is 0 to 127 over 128 steps.
		switch c.dst {
		case dstPitch:
			a.keyPitch += s * g
			a.keyPitchSet = true
			a.pitch += s * o
		case dstEG1Hold:
			a.keyHold1 += s * g
			a.eg1[egHold] += s * o
		case dstEG1Decay:
			a.keyDecay1 += s * g
			a.eg1[egDecay] += s * o
		case dstEG2Hold:
			a.keyHold2 += s * g
			a.eg2[egHold] += s * o
		case dstEG2Decay:
			a.keyDecay2 += s * g
			a.eg2[egDecay] += s * o
		}
	}
}

// constant applies a connection without a source.
func (a *acc) constant(c conn, s float64) {
	tc := func() float64 {
		if c.scale == noTime {
			return math.Inf(-1)
		}
		return s
	}
	switch c.dst {
	case dstGain:
		a.atten = float64(c.scale) / 655360
	case dstPitch:
		a.pitch = s
	case dstPan:
		a.pan = s
	case dstChorus:
		a.chorus = s
	case dstReverb:
		a.reverb = s
	case dstCutoff:
		a.cutoff, a.cutoffSet = s, true
	case dstQ:
		a.q = s
	case dstLFOFreq:
		a.lfoFreq = s
	case dstLFODelay:
		a.lfoDelay = tc()
	case dstVibFreq:
		a.vibFreq = s
	case dstVibDelay:
		a.vibDelay = tc()
	case dstEG1Delay:
		a.eg1[egDelay] = tc()
	case dstEG1Attack:
		a.eg1[egAttack] = tc()
	case dstEG1Hold:
		a.eg1[egHold] = tc()
	case dstEG1Decay:
		a.eg1[egDecay] = tc()
	case dstEG1Rel:
		a.eg1[egRelease] = tc()
	case dstEG1Sus:
		a.sus1 = s
	case dstEG2Delay:
		a.eg2[egDelay] = tc()
	case dstEG2Attack:
		a.eg2[egAttack] = tc()
	case dstEG2Hold:
		a.eg2[egHold] = tc()
	case dstEG2Decay:
		a.eg2[egDecay] = tc()
	case dstEG2Rel:
		a.eg2[egRelease] = tc()
	case dstEG2Sus:
		a.sus2 = s
	}
}

// seconds converts time cents to seconds; minus infinity is no time.
func seconds(tc float64) float64 {
	if math.IsInf(tc, -1) || math.IsNaN(tc) {
		return 0
	}
	return math.Exp2(math.Min(tc, maxTimeCents) / 1200)
}

// absHz converts absolute pitch cents to Hz.
func absHz(c float64) float64 { return absBase * math.Exp2(c/1200) }

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return math.Min(math.Max(v, lo), hi)
}

// keyRef is the key of the engine's key scaling reference: its envelope
// times are the Region times at key 60.
const keyRef = 60

// fill writes the accumulated values into r.
func (a *acc) fill(r *synth.Region) {
	// Key scaling. A DLS time is base + scale*key/128 time cents; the
	// engine scales the time at key 60 by 2^((60-key)*k/1200), so k is
	// minus scale/128 and the base moves to key 60.
	hold1 := a.eg1[egHold] + a.keyHold1*keyRef/128
	decay1 := a.eg1[egDecay] + a.keyDecay1*keyRef/128
	hold2 := a.eg2[egHold] + a.keyHold2*keyRef/128
	decay2 := a.eg2[egDecay] + a.keyDecay2*keyRef/128
	r.KeyToVolHold, r.KeyToVolDecay = -a.keyHold1/128, -a.keyDecay1/128
	r.KeyToModHold, r.KeyToModDecay = -a.keyHold2/128, -a.keyDecay2/128

	// The decay and release of EG1 are the time for the full 96 dB range;
	// the engine's are the time for 100 dB, so the same slope takes 100/96
	// as long. EG2 is linear over its whole range in both.
	vol := engineRange / float64(egSustainRange)
	r.VolumeEnvelope = synth.DAHDSR{
		Delay:   seconds(a.eg1[egDelay]),
		Attack:  seconds(a.eg1[egAttack]),
		Hold:    seconds(hold1),
		Decay:   seconds(decay1) * vol,
		Release: seconds(a.eg1[egRelease]) * vol,
		Sustain: egSustainRange * (1 - clamp(a.sus1, 0, 1000)/1000),
	}
	r.ModulationEnvelope = synth.DAHDSR{
		Delay:   seconds(a.eg2[egDelay]),
		Attack:  seconds(a.eg2[egAttack]),
		Hold:    seconds(hold2),
		Decay:   seconds(decay2),
		Release: seconds(a.eg2[egRelease]),
		Sustain: clamp(a.sus2, 0, 1000) / 1000,
	}

	r.ModulationLFO = synth.LFO{
		Delay:     seconds(a.lfoDelay),
		Frequency: absHz(clamp(a.lfoFreq, minLFOFreq, maxLFOFreq)),
	}
	r.VibratoLFO = synth.LFO{
		Delay:     seconds(a.vibDelay),
		Frequency: absHz(clamp(a.vibFreq, minLFOFreq, maxLFOFreq)),
	}
	r.ModLFOToPitch = a.lfoPitch
	// The engine's volume modulation is a gain: positive raises it.
	r.ModLFOToVolume = -a.lfoAtten
	r.ModLFOToFilter = a.lfoCutoff
	r.VibLFOToPitch = a.vibPitch
	r.ModEnvToPitch = a.eg2Pitch
	r.ModEnvToFilter = a.eg2Cutoff

	r.Tune = a.pitch
	// The key to pitch scale applies around the unity note, as the
	// SoundFont scaleTuning does and as FluidSynth and Wine convert it, so
	// the unity note plays at the sample pitch whatever the scale.
	r.ScaleTuning = 100
	if a.keyPitchSet {
		r.ScaleTuning = a.keyPitch / 128
	}
	r.Attenuation = math.Max(a.atten, 0)
	r.Pan = clamp(a.pan/500, -1, 1)
	r.ReverbSend = clamp(a.reverb/1000, 0, 1)
	r.ChorusSend = clamp(a.chorus/1000, 0, 1)

	// The resonance is in 0.1 dB, as the gain (tag W): with lScale 10, 50,
	// 100 and 200 dB*65536 Apple DLSMusicDevice, FluidSynth and
	// SpessaSynth (weights 2, 1, 1) lower a sine two octaves below the
	// cutoff by 0.2 to 0.4, 2.0 to 2.2, 4.4 to 4.5 and 9.3 to 9.5 dB, half
	// the resonance in 0.1 dB as in SoundFont 2.04, which the engine's
	// FilterResonanceSF2 follows. Without a cutoff the filter is open; the
	// engine still sweeps it from there.
	r.FilterCutoff, r.FilterQ = 0, clamp(a.q/10, 0, maxQ)
	if a.cutoffSet && a.cutoff < openCutoff {
		r.FilterCutoff = absHz(math.Max(a.cutoff, minCutoff))
	}
}
