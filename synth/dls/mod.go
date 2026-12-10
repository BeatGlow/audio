package dls

import (
	"math"
	"reflect"

	"github.com/BeatGlow/audio/synth"
)

// More connection sources, DLS Level 2 section 1.14. The controllers are
// srcCC0 plus the controller number.
const (
	srcPitchWheel   = 0x0006
	srcPolyPressure = 0x0007
	srcChanPressure = 0x0008
	srcCC0          = 0x0080
	srcRPN0         = 0x0100 // pitch bend range.
)

// More destinations.
const dstKeyNumber = 0x0005

// Transform shapes of the output, control and source fields of usTransform.
const (
	shapeLinear = iota
	shapeConcave
	shapeConvex
	shapeSwitch
)

const (
	ctlShift   = 4
	srcShift   = 10
	shapeMask  = 0xf
	ctlInvert  = 1 << 8
	ctlBipolar = 1 << 9
)

// A conversion is what a connection that is not a fixed Region field becomes.
type conversion struct {
	mods              []synth.Modulator
	noDefaultVelocity bool
}

// engineDefaults are the engine's own default modulation written as DLS
// connections. A connection with the key of one of these is converted to
// the difference from it, so that adding it to the engine's modulation
// gives the connection and not a double. When the shape differs
// (curve or polarity), the default is cancelled with a modulator of its
// shape and negated amount, and the connection is added whole; the
// default velocity curve is switched off with NoDefaultVelocity instead.
//
// The gain defaults are 96 dB of attenuation with a concave curve and
// negative polarity. A DLS Level 1 file writes this as the concave output
// transform with no source transform; for the sources and destination of
// the defaults that form is read as the same curve.
var defaults = func() map[[3]uint16]conn {
	concaveDown := uint16(shapeConcave<<srcShift) | transInvert
	d := []conn{
		{src: srcVelocity, dst: dstGain, trans: concaveDown, scale: 960 << 16},
		{src: srcCC0 + 7, dst: dstGain, trans: concaveDown, scale: 960 << 16},
		{src: srcCC0 + 11, dst: dstGain, trans: concaveDown, scale: 960 << 16},
		// The engine pans CC 10 over the full width, which DLS writes as
		// 50.8% (Table 6) so that 127 reaches the right side.
		{src: srcCC0 + 10, dst: dstPan, trans: transBipolar, scale: 508 << 16},
		// The SoundFont 2.04 sends of 20% (sections 8.4.8 and 8.4.9).
		{src: srcCC0 + 91, dst: dstReverb, scale: 200 << 16},
		{src: srcCC0 + 93, dst: dstChorus, scale: 200 << 16},
		{src: srcPitchWheel, ctl: srcRPN0, dst: dstPitch, trans: transBipolar, scale: 12800 << 16},
		// The engine's mod wheel vibrato of 50 cents (SoundFont 2.04 8.4.3).
		{src: srcVibrato, ctl: srcCC0 + 1, dst: dstPitch, trans: transBipolar, scale: 50 << 16},
	}
	m := make(map[[3]uint16]conn, len(d))
	for _, c := range d {
		m[c.key()] = c
	}
	return m
}()

var velocityGainKey = [3]uint16{srcVelocity, 0, dstGain}

// implied are the DLS Level 2.2 default connections (Tables 5 and 6) that
// differ from the engine's: the CC 91 and CC 93 sends are 100% and the mod
// wheel to vibrato is 0 cents (also 0 in DLS Level 1, Table 2). A region
// without its own connection of the same key gets the difference.
var implied = []conn{
	{src: srcCC0 + 91, dst: dstReverb, scale: 1000 << 16},
	{src: srcCC0 + 93, dst: dstChorus, scale: 1000 << 16},
	{src: srcVibrato, ctl: srcCC0 + 1, dst: dstPitch, trans: transBipolar, scale: 0},
}

// impliedMods returns the modulators for the implied defaults that conns
// does not set.
func impliedMods(conns []conn) []synth.Modulator {
	var mods []synth.Modulator
	for _, d := range implied {
		set := false
		for _, c := range conns {
			set = set || c.key() == d.key()
		}
		if set {
			continue
		}
		if cv, ok := convert(d); ok {
			mods = append(mods, cv.mods...)
		}
	}
	return mods
}

// legacyDefault rewrites the DLS Level 1 spelling of the gain defaults, the
// concave output transform, as the source transform of Level 2.
func legacyDefault(c conn) conn {
	if c.dst != dstGain || c.trans&transOutput != shapeConcave || c.ctl != 0 {
		return c
	}
	if c.src != srcVelocity && c.src != srcCC0+7 && c.src != srcCC0+11 {
		return c
	}
	if c.trans&^transOutput != 0 {
		return c
	}
	c.trans = uint16(shapeConcave<<srcShift) | transInvert
	return c
}

// shape applies a transform shape to y in 0 to 1, as SoundFont 2.04 section
// 8.2.1 does: a concave curve falls slowly at first, over a range of 96 dB.
func shape(kind int, y float64) float64 {
	switch kind {
	case shapeConcave:
		if y <= 0 {
			return 0
		}
		if y >= 1 {
			return 1
		}
		return math.Min(-40.0/96*math.Log10(1-y), 1)
	case shapeConvex:
		if y <= 0 {
			return 0
		}
		if y >= 1 {
			return 1
		}
		return math.Max(1+40.0/96*math.Log10(y), 0)
	case shapeSwitch:
		if y >= 0.5 {
			return 1
		}
		return 0
	}
	return y
}

// sevenBit reports whether a source has 128 values and so can carry a Table.
func sevenBit(s synth.ModSource) bool {
	switch s {
	case synth.ModSourceVelocity, synth.ModSourceKey, synth.ModSourcePolyPressure,
		synth.ModSourceChannelPressure, synth.ModSourcePitchWheel, synth.ModSourceCC:
		return true
	}
	return false
}

// modInput maps a connection source with its transform bits.
func modInput(src uint16, kind int, invert, bipolar bool) (synth.ModInput, bool) {
	var in synth.ModInput
	switch {
	case src == srcNone:
		return in, true
	case src == srcVelocity:
		in.Source = synth.ModSourceVelocity
	case src == srcKey:
		in.Source = synth.ModSourceKey
	case src == srcPitchWheel:
		in.Source = synth.ModSourcePitchWheel
	case src == srcPolyPressure:
		in.Source = synth.ModSourcePolyPressure
	case src == srcChanPressure:
		in.Source = synth.ModSourceChannelPressure
	case src == srcRPN0:
		in.Source = synth.ModSourcePitchWheelSensitivity
	case src == srcEG1:
		in.Source = synth.ModSourceVolEnv
	case src == srcEG2:
		in.Source = synth.ModSourceModEnv
	case src == srcLFO:
		in.Source = synth.ModSourceModLFO
	case src == srcVibrato:
		in.Source = synth.ModSourceVibLFO
	case src >= srcCC0 && src < srcCC0+128:
		in.Source, in.CC = synth.ModSourceCC, uint8(src-srcCC0)
	default:
		return in, false
	}
	if kind > shapeSwitch {
		return in, false
	}
	if in.Source == synth.ModSourceModLFO || in.Source == synth.ModSourceVibLFO {
		// An LFO is bipolar already: only the invert flag applies.
		bipolar = false
	}
	in.Curve, in.Bipolar, in.Negative = synth.ModCurve(kind), bipolar, invert
	return in, true
}

// modDest maps a destination to the modulator destination and the factor
// from lScale/65536 to its units.
func modDest(dst uint16) (synth.ModDest, float64, bool) {
	switch dst {
	case dstPitch:
		return synth.ModDestPitch, 1, true
	case dstGain:
		// 0.1 dB, and positive is attenuation in both.
		return synth.ModDestAttenuation, 0.1, true
	case dstPan:
		return synth.ModDestPan, 1.0 / 500, true
	case dstChorus:
		return synth.ModDestChorusSend, 1.0 / 1000, true
	case dstReverb:
		return synth.ModDestReverbSend, 1.0 / 1000, true
	case dstCutoff:
		return synth.ModDestFilterCutoff, 1, true
	case dstQ:
		return synth.ModDestFilterQ, 0.1, true
	case dstLFOFreq:
		return synth.ModDestModLFOFrequency, 1, true
	case dstVibFreq:
		return synth.ModDestVibLFOFrequency, 1, true
	case dstEG1Delay:
		return synth.ModDestVolDelay, 1, true
	case dstEG1Attack:
		return synth.ModDestVolAttack, 1, true
	case dstEG1Hold:
		return synth.ModDestVolHold, 1, true
	case dstEG1Decay:
		return synth.ModDestVolDecay, 1, true
	case dstEG1Rel:
		return synth.ModDestVolRelease, 1, true
	case dstEG1Sus:
		// The level in 0.1% is dB of attenuation over 96 dB, reversed.
		return synth.ModDestVolSustain, -96.0 / 1000, true
	case dstEG2Delay:
		return synth.ModDestModDelay, 1, true
	case dstEG2Attack:
		return synth.ModDestModAttack, 1, true
	case dstEG2Hold:
		return synth.ModDestModHold, 1, true
	case dstEG2Decay:
		return synth.ModDestModDecay, 1, true
	case dstEG2Rel:
		return synth.ModDestModRelease, 1, true
	case dstEG2Sus:
		return synth.ModDestModSustain, 1.0 / 1000, true
	}
	return 0, 0, false
}

// keyFactor corrects the key number, 0 to 127 over 128 steps in DLS and over
// 127 in a modulator input.
func keyFactor(src uint16) float64 {
	if src == srcKey {
		return 127.0 / 128
	}
	return 1
}

// depth maps an LFO, vibrato or EG2 connection with a controller to the
// engine's depth field of its destination, when there is one: the
// generator is part of the engine, so the connection only scales its depth
// and the modulator has no source. It reports false when the connection
// needs a general modulator: no controller, a non-linear transform, an
// inverted or bipolar EG2 (these move the constant part of the destination)
// or a destination without a depth field. m has the controller set.
func depth(c conn, m synth.Modulator, s float64, out int) (synth.Modulator, bool) {
	switch c.src {
	case srcLFO, srcVibrato, srcEG2:
	default:
		return m, false
	}
	if c.ctl == 0 || out != shapeLinear || int(c.trans>>srcShift)&shapeMask != shapeLinear {
		return m, false
	}
	invert := c.trans&transInvert != 0
	bipolar := c.trans&transBipolar != 0
	sign := 1.0
	switch c.src {
	case srcEG2:
		if invert || bipolar {
			return m, false
		}
		switch c.dst {
		case dstPitch:
			m.Dest = synth.ModDestModEnvToPitch
		case dstCutoff:
			m.Dest = synth.ModDestModEnvToFilter
		default:
			return m, false
		}
	default:
		if invert {
			sign = -1
		}
		mod := c.src == srcLFO
		switch {
		case c.dst == dstPitch && mod:
			m.Dest = synth.ModDestModLFOToPitch
		case c.dst == dstPitch:
			m.Dest = synth.ModDestVibLFOToPitch
		case c.dst == dstCutoff && mod:
			m.Dest = synth.ModDestModLFOToFilter
		case c.dst == dstGain && mod:
			// The engine's volume modulation is a gain.
			m.Dest = synth.ModDestModLFOToVolume
			sign *= -0.1
		default:
			return m, false
		}
	}
	m.Amount = s * sign * keyFactor(c.ctl)
	return m, true
}

// engineVolEnv reports whether c is the DLS connection of EG1 to
// attenuation of 96 dB (Level 1 Table 2, Level 2 default connections),
// which is the engine's own volume envelope.
func engineVolEnv(c conn) bool {
	return c.src == srcEG1 && c.dst == dstGain && c.ctl == 0 && c.trans == 0 && c.scale == 960<<16
}

// one builds the single modulator of c, before defaults are considered.
func one(c conn) (synth.Modulator, bool) {
	var m synth.Modulator
	s := float64(c.scale) / 65536
	if c.scale == noTime {
		return m, false
	}
	ctl, ok := modInput(c.ctl, int(c.trans>>ctlShift)&shapeMask, c.trans&ctlInvert != 0, c.trans&ctlBipolar != 0)
	if !ok {
		return m, false
	}
	m.AmountSource = ctl
	out := int(c.trans & transOutput)
	if m, ok := depth(c, m, s, out); ok {
		return m, true
	}
	dest, f, ok := modDest(c.dst)
	if !ok {
		return m, false
	}
	m.Dest = dest
	in, ok := modInput(c.src, int(c.trans>>srcShift)&shapeMask, c.trans&transInvert != 0, c.trans&transBipolar != 0)
	if !ok {
		return m, false
	}
	m.Source = in
	m.Amount = s * f * keyFactor(c.src) * keyFactor(c.ctl)
	if out != shapeLinear {
		// An output transform shapes the product. For one 7 bit source
		// and no controller it is a function of that source, a Table.
		if out > shapeSwitch || c.ctl != 0 || !sevenBit(in.Source) || in.Negative || in.Bipolar {
			return m, false
		}
		t := make([]float32, 128)
		for i := range t {
			t[i] = float32(shape(out, shape(int(in.Curve), float64(i)/127)))
		}
		m.Source.Table = t
	}
	return m, true
}

// convert turns a connection that is not a fixed Region field into
// modulators. It reports false for a connection that has no equivalent.
func convert(c conn) (conversion, bool) {
	var cv conversion
	c = legacyDefault(c)
	if c.src == srcEG1 && c.dst == dstGain {
		// Adding any other EG1 gain to the engine's envelope would
		// double it.
		return cv, engineVolEnv(c)
	}
	m, ok := one(c)
	if !ok {
		return cv, false
	}
	d, isDefault := defaults[c.key()]
	if !isDefault {
		if m.Amount != 0 {
			cv.mods = []synth.Modulator{m}
		}
		return cv, true
	}
	dm, _ := one(d)
	same := reflect.DeepEqual(m.Source, dm.Source) && reflect.DeepEqual(m.AmountSource, dm.AmountSource) && m.Dest == dm.Dest
	switch {
	case c.key() == velocityGainKey:
		if !same || math.Abs(m.Amount-dm.Amount) > 1e-6 {
			cv.noDefaultVelocity = true
			cv.mods = []synth.Modulator{m}
		}
	case same:
		if m.Amount -= dm.Amount; math.Abs(m.Amount) > 1e-9 {
			cv.mods = []synth.Modulator{m}
		}
	default:
		dm.Amount = -dm.Amount
		cv.mods = []synth.Modulator{dm, m}
	}
	return cv, true
}
