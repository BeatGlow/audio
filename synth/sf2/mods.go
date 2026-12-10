package sf2

import (
	"strconv"

	"github.com/BeatGlow/audio/synth"
)

// maxZoneMods caps the modulators kept for one zone after the global zone
// is merged in, and for the preset side of a region, so that a hostile file
// cannot multiply a large modulator list by its region count.
const maxZoneMods = 128

// Fields of sfModSrcOper, SoundFont 2.04 section 8.2.1.
const (
	srcIndexMask = 0x007f
	srcCC        = 0x0080
	srcNegative  = 0x0100
	srcBipolar   = 0x0200
	srcTypeShift = 10
)

// modTransAbsolute is the absolute value transform of section 8.3.
const modTransAbsolute = 2

// modDestLink is bit 15 of sfModDestOper, which makes the destination
// another modulator (section 8.2.2).
const modDestLink = 0x8000

// genDest maps a generator to the modulator destination and the factor that
// converts a raw modulator amount of that generator to the unit of the
// destination.
type genDest struct {
	dest  synth.ModDest
	scale float64
}

var genDests = map[int]genDest{
	genInitialFilterFc: {synth.ModDestFilterCutoff, 1},
	genInitialFilterQ:  {synth.ModDestFilterQ, 0.1},
	// Section 9.5: a modulator amount is in the units of its destination
	// generator, cB here; the emuAttenuation factor of the generator itself
	// does not apply.
	genInitialAttenuation:     {synth.ModDestAttenuation, 0.1},
	genPan:                    {synth.ModDestPan, 1.0 / 500},
	genReverbEffectsSend:      {synth.ModDestReverbSend, 1.0 / 1000},
	genChorusEffectsSend:      {synth.ModDestChorusSend, 1.0 / 1000},
	genModLfoToPitch:          {synth.ModDestModLFOToPitch, 1},
	genVibLfoToPitch:          {synth.ModDestVibLFOToPitch, 1},
	genModEnvToPitch:          {synth.ModDestModEnvToPitch, 1},
	genModLfoToFilterFc:       {synth.ModDestModLFOToFilter, 1},
	genModEnvToFilterFc:       {synth.ModDestModEnvToFilter, 1},
	genModLfoToVolume:         {synth.ModDestModLFOToVolume, 0.1},
	genFreqModLFO:             {synth.ModDestModLFOFrequency, 1},
	genFreqVibLFO:             {synth.ModDestVibLFOFrequency, 1},
	genDelayVolEnv:            {synth.ModDestVolDelay, 1},
	genAttackVolEnv:           {synth.ModDestVolAttack, 1},
	genHoldVolEnv:             {synth.ModDestVolHold, 1},
	genDecayVolEnv:            {synth.ModDestVolDecay, 1},
	genSustainVolEnv:          {synth.ModDestVolSustain, 0.1},
	genReleaseVolEnv:          {synth.ModDestVolRelease, 1},
	genDelayModEnv:            {synth.ModDestModDelay, 1},
	genAttackModEnv:           {synth.ModDestModAttack, 1},
	genHoldModEnv:             {synth.ModDestModHold, 1},
	genDecayModEnv:            {synth.ModDestModDecay, 1},
	genSustainModEnv:          {synth.ModDestModSustain, -1.0 / 1000}, // region sustain is 1 - value/1000.
	genReleaseModEnv:          {synth.ModDestModRelease, 1},
	genFineTune:               {synth.ModDestPitch, 1},
	genCoarseTune:             {synth.ModDestPitch, 100},
	genStartAddrsOffset:       {synth.ModDestSampleStart, 1},
	genStartAddrsCoarseOffset: {synth.ModDestSampleStart, 32768},
}

// genNames names the generators for [Info.UnsupportedModulatorKinds].
var genNames = [numGens]string{
	"startAddrsOffset", "endAddrsOffset", "startloopAddrsOffset", "endloopAddrsOffset",
	"startAddrsCoarseOffset", "modLfoToPitch", "vibLfoToPitch", "modEnvToPitch",
	"initialFilterFc", "initialFilterQ", "modLfoToFilterFc", "modEnvToFilterFc",
	"endAddrsCoarseOffset", "modLfoToVolume", "unused1", "chorusEffectsSend",
	"reverbEffectsSend", "pan", "unused2", "unused3", "unused4",
	"delayModLFO", "freqModLFO", "delayVibLFO", "freqVibLFO",
	"delayModEnv", "attackModEnv", "holdModEnv", "decayModEnv", "sustainModEnv", "releaseModEnv",
	"keynumToModEnvHold", "keynumToModEnvDecay",
	"delayVolEnv", "attackVolEnv", "holdVolEnv", "decayVolEnv", "sustainVolEnv", "releaseVolEnv",
	"keynumToVolEnvHold", "keynumToVolEnvDecay",
	"instrument", "reserved1", "keyRange", "velRange", "startloopAddrsCoarseOffset",
	"keynum", "velocity", "initialAttenuation", "reserved2", "endloopAddrsCoarseOffset",
	"coarseTune", "fineTune", "sampleID", "sampleModes", "reserved3", "scaleTuning",
	"exclusiveClass", "overridingRootKey", "unused5", "endOper",
}

// decodeSource converts an sfModSrcOper or sfModAmtSrcOper. It reports false
// for a source that SoundFont 2.04 does not define or forbids: reserved
// curve types, controller links, and the continuous controllers that are
// not allowed as sources (bank select, data entry, NRPN and RPN selection
// and the channel mode messages).
func decodeSource(v uint16) (synth.ModInput, bool) {
	idx := uint8(v & srcIndexMask)
	typ := v >> srcTypeShift
	if typ > 3 {
		return synth.ModInput{}, false
	}
	in := synth.ModInput{
		Curve:    synth.ModCurve(typ),
		Negative: v&srcNegative != 0,
		Bipolar:  v&srcBipolar != 0,
	}
	if v&srcCC != 0 {
		switch {
		case idx == 0, idx == 6, idx == 32, idx == 38, idx >= 98 && idx <= 101, idx >= 120:
			return synth.ModInput{}, false
		}
		in.Source, in.CC = synth.ModSourceCC, idx
		return in, true
	}
	switch idx {
	case 0:
		return synth.ModInput{}, true
	case 2:
		in.Source = synth.ModSourceVelocity
	case 3:
		in.Source = synth.ModSourceKey
	case 10:
		in.Source = synth.ModSourcePolyPressure
	case 13:
		in.Source = synth.ModSourceChannelPressure
	case 14:
		in.Source = synth.ModSourcePitchWheel
	case 16:
		in.Source = synth.ModSourcePitchWheelSensitivity
	default:
		return synth.ModInput{}, false
	}
	return in, true
}

// decodeMod converts a record to a [synth.Modulator] whose Amount is in the
// unit of its destination. When the record cannot be represented it returns
// the reason instead.
func decodeMod(m modRec) (mod synth.Modulator, reason string) {
	if m.dest&modDestLink != 0 {
		return mod, "linked modulator"
	}
	switch m.trans {
	case 0:
	case modTransAbsolute:
		return mod, "absolute value transform"
	default:
		return mod, "unknown transform " + strconv.Itoa(int(m.trans))
	}
	var ok bool
	if mod.Source, ok = decodeSource(m.src); !ok {
		return mod, "unsupported source"
	}
	if mod.AmountSource, ok = decodeSource(m.amtSrc); !ok {
		return mod, "unsupported amount source"
	}
	gd, ok := genDests[int(m.dest)]
	if !ok {
		if int(m.dest) < numGens {
			return mod, "destination " + genNames[m.dest]
		}
		return mod, "destination " + strconv.Itoa(int(m.dest))
	}
	mod.Dest = gd.dest
	mod.Amount = float64(m.amount) * gd.scale
	return mod, ""
}

// countMods tallies the records of pmod and imod, ignoring the all-zero
// terminal records.
func countMods(info *Info, lists ...[]modRec) {
	for _, l := range lists {
		for _, m := range l {
			if m == (modRec{}) {
				continue
			}
			info.Modulators++
			if _, reason := decodeMod(m); reason != "" {
				info.UnsupportedModulators++
				if info.UnsupportedModulatorKinds == nil {
					info.UnsupportedModulatorKinds = map[string]int{}
				}
				info.UnsupportedModulatorKinds[reason]++
				continue
			}
			info.AppliedModulators++
		}
	}
}

// modIdentity is a record without its amount. Two modulators of a zone with
// the same identity are the same modulator (section 8.2.1).
func modIdentity(m modRec) modRec {
	m.amount = 0
	return m
}

// mergeMods returns the modulators of base with those of over on top; one
// of over replaces the modulator of base that is identical to it. Identical
// modulators within a list keep the last. Terminal records are dropped.
func mergeMods(base, over []modRec) []modRec {
	out := make([]modRec, 0, len(base)+len(over))
	at := map[modRec]int{}
	for _, l := range [2][]modRec{base, over} {
		for _, m := range l {
			if m == (modRec{}) {
				continue
			}
			id := modIdentity(m)
			if i, ok := at[id]; ok {
				out[i] = m
				continue
			}
			at[id] = len(out)
			out = append(out, m)
		}
	}
	return out[:min(len(out), maxZoneMods)]
}

// zoneMods returns the modulator records of zone j of a bag list.
func zoneMods(bags []bagRec, j int, mods []modRec) []modRec {
	end := len(mods)
	if j+1 < len(bags) {
		end = bags[j+1].mod
	}
	return mods[min(bags[j].mod, end):end]
}

// applyMods converts the modulators of one instrument and preset zone pair
// to reg.Modulators and reg.NoDefaultVelocity.
//
// An instrument modulator that is identical in source, destination, amount
// source and transform to one of the default modulators of section 8.4
// replaces it. The engine applies the defaults itself, so the region gets
// a modulator with the difference of the two amounts, which makes the sum
// equal the new value. The default velocity to attenuation modulator is a
// curve of the engine and not a modulator: an instrument override with
// amount 0 sets NoDefaultVelocity, and an override with another amount
// gets the difference modulator, which relies on the engine curve being
// that of section 8.4.1.
//
// Preset modulators add to the instrument ones (section 9.5), and to the
// default when the instrument does not override it, so they are emitted
// with their own amount. Records that cannot be represented are skipped.
func applyMods(reg *synth.Region, imods, pmods []modRec) {
	for _, m := range imods {
		mod, reason := decodeMod(m)
		if reason != "" {
			continue
		}
		if d, ok := defaultFor(m); ok {
			if d.dest == genInitialAttenuation && d.src == defaultVelocityAttenuation.src && m.amount == 0 {
				reg.NoDefaultVelocity = true
				continue
			}
			mod.Amount = float64(int(m.amount)-int(d.amount)) * genDests[int(m.dest)].scale
		}
		reg.Modulators = appendMod(reg.Modulators, mod)
	}
	for _, m := range pmods[:min(len(pmods), maxZoneMods)] {
		if mod, reason := decodeMod(m); reason == "" {
			reg.Modulators = appendMod(reg.Modulators, mod)
		}
	}
}

// appendMod appends a modulator that has an effect.
func appendMod(l []synth.Modulator, m synth.Modulator) []synth.Modulator {
	if m.Amount == 0 || m.Source.Source == synth.ModSourceNone {
		return l
	}
	return append(l, m)
}

// defaultFor returns the default modulator that m replaces.
func defaultFor(m modRec) (modRec, bool) {
	id := modIdentity(m)
	for _, d := range defaultModulators {
		if modIdentity(d) == id {
			return d, true
		}
	}
	return modRec{}, false
}
