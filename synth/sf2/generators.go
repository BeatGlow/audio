package sf2

import "math"

// Generator numbers of SoundFont 2.04, section 8.1.2.
const (
	genStartAddrsOffset         = 0
	genEndAddrsOffset           = 1
	genStartloopAddrsOffset     = 2
	genEndloopAddrsOffset       = 3
	genStartAddrsCoarseOffset   = 4
	genModLfoToPitch            = 5
	genVibLfoToPitch            = 6
	genModEnvToPitch            = 7
	genInitialFilterFc          = 8
	genInitialFilterQ           = 9
	genModLfoToFilterFc         = 10
	genModEnvToFilterFc         = 11
	genEndAddrsCoarseOffset     = 12
	genModLfoToVolume           = 13
	genChorusEffectsSend        = 15
	genReverbEffectsSend        = 16
	genPan                      = 17
	genDelayModLFO              = 21
	genFreqModLFO               = 22
	genDelayVibLFO              = 23
	genFreqVibLFO               = 24
	genDelayModEnv              = 25
	genAttackModEnv             = 26
	genHoldModEnv               = 27
	genDecayModEnv              = 28
	genSustainModEnv            = 29
	genReleaseModEnv            = 30
	genKeynumToModEnvHold       = 31
	genKeynumToModEnvDecay      = 32
	genDelayVolEnv              = 33
	genAttackVolEnv             = 34
	genHoldVolEnv               = 35
	genDecayVolEnv              = 36
	genSustainVolEnv            = 37
	genReleaseVolEnv            = 38
	genKeynumToVolEnvHold       = 39
	genKeynumToVolEnvDecay      = 40
	genInstrument               = 41
	genKeyRange                 = 43
	genVelRange                 = 44
	genStartloopAddrsCoarseOffs = 45
	genKeynum                   = 46
	genVelocity                 = 47
	genInitialAttenuation       = 48
	genEndloopAddrsCoarseOffset = 50
	genCoarseTune               = 51
	genFineTune                 = 52
	genSampleID                 = 53
	genSampleModes              = 54
	genScaleTuning              = 56
	genExclusiveClass           = 57
	genOverridingRootKey        = 58

	numGens = 61
)

// noTime is the raw timecents value that stands for no time at all.
const noTime = -32768

// genInfo is one row of the generator table of section 8.1.3.
type genInfo struct {
	used     bool  // false for unused and reserved generators.
	preset   bool  // valid in a preset zone, where it is relative.
	def      int32 // default value.
	lo, hi   int32 // valid range.
	timeCent bool  // a timecents generator, where noTime means zero.
}

var genTable = buildGenTable()

func buildGenTable() (t [numGens]genInfo) {
	set := func(g int, def, lo, hi int32, preset bool) {
		t[g] = genInfo{used: true, preset: preset, def: def, lo: lo, hi: hi}
	}
	timeGen := func(g int, hi int32) {
		set(g, -12000, -12000, hi, true)
		t[g].timeCent = true
	}
	for _, g := range []int{
		genStartAddrsOffset, genEndAddrsOffset, genStartloopAddrsOffset, genEndloopAddrsOffset,
		genStartAddrsCoarseOffset, genEndAddrsCoarseOffset, genStartloopAddrsCoarseOffs,
		genEndloopAddrsCoarseOffset,
	} {
		set(g, 0, -math.MaxInt32, math.MaxInt32, false)
	}
	set(genModLfoToPitch, 0, -12000, 12000, true)
	set(genVibLfoToPitch, 0, -12000, 12000, true)
	set(genModEnvToPitch, 0, -12000, 12000, true)
	set(genInitialFilterFc, 13500, 1500, 13500, true)
	set(genInitialFilterQ, 0, 0, 960, true)
	set(genModLfoToFilterFc, 0, -12000, 12000, true)
	set(genModEnvToFilterFc, 0, -12000, 12000, true)
	set(genModLfoToVolume, 0, -960, 960, true)
	set(genChorusEffectsSend, 0, 0, 1000, true)
	set(genReverbEffectsSend, 0, 0, 1000, true)
	set(genPan, 0, -500, 500, true)
	timeGen(genDelayModLFO, 5000)
	set(genFreqModLFO, 0, -16000, 4500, true)
	timeGen(genDelayVibLFO, 5000)
	set(genFreqVibLFO, 0, -16000, 4500, true)
	timeGen(genDelayModEnv, 5000)
	timeGen(genAttackModEnv, 8000)
	timeGen(genHoldModEnv, 5000)
	timeGen(genDecayModEnv, 8000)
	set(genSustainModEnv, 0, 0, 1000, true)
	timeGen(genReleaseModEnv, 8000)
	set(genKeynumToModEnvHold, 0, -1200, 1200, true)
	set(genKeynumToModEnvDecay, 0, -1200, 1200, true)
	timeGen(genDelayVolEnv, 5000)
	timeGen(genAttackVolEnv, 8000)
	timeGen(genHoldVolEnv, 5000)
	timeGen(genDecayVolEnv, 8000)
	set(genSustainVolEnv, 0, 0, 1440, true)
	timeGen(genReleaseVolEnv, 8000)
	set(genKeynumToVolEnvHold, 0, -1200, 1200, true)
	set(genKeynumToVolEnvDecay, 0, -1200, 1200, true)
	// Ranges hold two bytes, low and high; they intersect instead of adding.
	set(genKeyRange, 0x7f00, 0, 0xffff, true)
	set(genVelRange, 0x7f00, 0, 0xffff, true)
	set(genKeynum, -1, -1, 127, false)
	set(genVelocity, -1, -1, 127, false)
	set(genInitialAttenuation, 0, 0, 1440, true)
	set(genCoarseTune, 0, -120, 120, true)
	set(genFineTune, 0, -99, 99, true)
	set(genSampleModes, 0, 0, 3, false)
	set(genScaleTuning, 100, 0, 1200, true)
	set(genExclusiveClass, 0, 0, 127, false)
	set(genOverridingRootKey, -1, -1, 127, false)
	return t
}

func clamp32(v, lo, hi int32) int32 {
	return min(max(v, lo), hi)
}

// zone is the generator list of one preset or instrument zone.
type zone struct {
	set  [numGens]bool
	mods []modRec // after the global zone is merged in.
	val  [numGens]int32
	link int32 // instrument or sample index; -1 when the zone has none.
}

// parseZone reads the generators of one zone. linkOper is genInstrument in a
// preset and genSampleID in an instrument. Following section 7.3 and 7.7,
// the link generator ends the list, a key range is only valid first and a
// velocity range only first or right after a key range; other generators in
// those positions are ignored, as are unused and out-of-place ones.
func parseZone(gens []genRec, linkOper int) zone {
	z := zone{link: -1}
	for i, g := range gens {
		op := int(g.oper)
		if op >= numGens {
			continue
		}
		switch {
		case op == linkOper:
			z.link = int32(g.amount)
			return z
		case op == genKeyRange && i != 0:
			continue
		case op == genVelRange && i != 0 && (i != 1 || gens[0].oper != genKeyRange):
			continue
		case !genTable[op].used:
			continue
		}
		z.set[op] = true
		if op == genKeyRange || op == genVelRange {
			z.val[op] = int32(g.amount)
		} else {
			z.val[op] = int32(int16(g.amount))
		}
	}
	return z
}

// overlay returns the global zone with the local zone's generators on top.
func overlay(global *zone, local zone) zone {
	if global == nil {
		return local
	}
	z := *global
	for g := range numGens {
		if local.set[g] {
			z.set[g] = true
			z.val[g] = local.val[g]
		}
	}
	z.link = local.link
	z.mods = mergeMods(global.mods, local.mods)
	return z
}

// zoneRange returns the inclusive byte range of a range generator.
func (z *zone) zoneRange(g int) (lo, hi int) {
	v := genTable[g].def
	if z.set[g] {
		v = z.val[g]
	}
	return int(v & 0xff), int(v >> 8 & 0xff)
}

// zones splits the generators of a preset or instrument into the zones
// that reach a link, with the global zone folded in.
func zones(bags []bagRec, first, last int, gens []genRec, mods []modRec, linkOper int) []zone {
	var out []zone
	var global *zone
	for j := first; j < last; j++ {
		end := len(gens)
		if j+1 < len(bags) {
			end = bags[j+1].gen
		}
		z := parseZone(gens[bags[j].gen:end], linkOper)
		z.mods = mergeMods(nil, zoneMods(bags, j, mods))
		if z.link < 0 {
			if j == first && global == nil {
				g := z
				global = &g
			}
			// A later zone without a link generator is ignored.
			continue
		}
		out = append(out, overlay(global, z))
	}
	return out
}

// combine resolves one generator of an instrument zone and a preset zone:
// the instrument value is absolute, the preset value is added, and the sum
// is clamped to the range of the generator (sections 8.1.3 and 9.4).
func combine(iz, pz *zone, g int) int32 {
	t := &genTable[g]
	v := t.def
	if iz.set[g] {
		v = iz.val[g]
	}
	if t.timeCent && v == noTime {
		return noTime
	}
	v = clamp32(v, t.lo, t.hi)
	if t.preset && pz.set[g] {
		v = clamp32(v+pz.val[g], t.lo, t.hi)
	}
	return v
}

// instOnly resolves a generator that is only valid in instrument zones.
func instOnly(iz *zone, g int) int32 {
	t := &genTable[g]
	v := t.def
	if iz.set[g] {
		v = iz.val[g]
	}
	return clamp32(v, t.lo, t.hi)
}

func timecents(v int32) float64 {
	if v == noTime {
		return 0
	}
	return math.Exp2(float64(v) / 1200)
}

// absCentsHz converts absolute cents to Hz, with 0 cents at 8.176 Hz.
func absCentsHz(c int32) float64 { return 8.176 * math.Exp2(float64(c)/1200) }

func centibels(v int32) float64 { return float64(v) / 10 }

// emuAttenuation scales initialAttenuation. Banks are voiced on the EMU8000
// of the Sound Blaster AWE cards, which applies 0.04 dB per unit of this
// generator rather than the 0.1 dB that SoundFont 2.04 states, and
// FluidSynth applies the same factor. Without it the instruments of common
// General MIDI banks play 8 to 13 dB too quiet relative to their drums.
const emuAttenuation = 0.4
