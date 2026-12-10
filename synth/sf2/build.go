package sf2

import (
	"math"

	"github.com/BeatGlow/audio/synth"
)

// sampleInfo is a loaded sample with the header fields regions need.
type sampleInfo struct {
	synth.SampleData
	// loopStart and loopEnd are frames relative to the sample start; they
	// can lie outside the sample.
	loopStart, loopEnd int
	pitch              int // original pitch, a valid key.
	correction         int // cents.
	rom                bool
}

type sampleKey struct {
	start, end int
	compressed bool
}

// loadSamples converts the sample data and the shdr records. The result has
// one entry per shdr record, so that sample IDs index it; ROM and empty
// samples have no data.
func loadSamples(p *pdta, raw sdta) ([]sampleInfo, error) {
	frames := len(raw.smpl) / 2 // leniency: an odd trailing byte is dropped.
	have24 := len(raw.sm24) >= frames
	n := max(len(p.shdr)-1, 0)
	out := make([]sampleInfo, n)
	shared := map[sampleKey][]float32{}
	total := 0
	var jobs []*oggJob
	jobOf := map[sampleKey]*oggJob{}
	type pending struct {
		sample int
		job    *oggJob
	}
	var waiting []pending
	compressed := 0 // bytes in the distinct compressed ranges.
	// A file can point many headers at the same data. Identical ranges share
	// one buffer and the converted total stays within a small multiple of
	// the sample chunk, so a hostile file cannot multiply its own size.
	budget := 4*frames + 1<<16
	for i := range n {
		h := p.shdr[i]
		s := &out[i]
		s.Name = h.name
		s.RateHz = int(h.rate)
		if h.rate == 0 {
			s.RateHz = 44100
		}
		s.pitch = int(h.pitch)
		if s.pitch > 127 {
			s.pitch = 60
		}
		s.correction = int(h.correction)
		s.rom = h.typ&0x8000 != 0
		s.loopStart = int(int64(h.startLoop) - int64(h.start))
		s.loopEnd = int(int64(h.endLoop) - int64(h.start))
		if s.rom {
			continue
		}
		if h.typ&sampleTypeCompressed != 0 {
			// SF3: start and end are the byte range of an Ogg Vorbis stream
			// in smpl; the loop points count decoded frames from its start.
			s.loopStart, s.loopEnd = int(h.startLoop), int(h.endLoop)
			end := int(min(h.end, uint32(len(raw.smpl))))
			if h.start >= uint32(len(raw.smpl)) || end <= int(h.start) {
				continue
			}
			key := sampleKey{int(h.start), end, true}
			j, ok := jobOf[key]
			if !ok {
				size := end - int(h.start)
				// Distinct overlapping ranges would each walk the same
				// pages, so the bytes parsed stay within a multiple of smpl.
				if compressed += size; compressed > 2*len(raw.smpl)+1<<16 {
					return nil, errf("compressed sample headers cover %d bytes of a %d byte chunk", compressed, len(raw.smpl))
				}
				j = &oggJob{data: raw.smpl[h.start:end], maxFrame: min(framesPerByte*size+minSampleFrames, math.MaxInt32)}
				jobOf[key] = j
				jobs = append(jobs, j)
			}
			waiting = append(waiting, pending{i, j})
			continue
		}
		start, end := int(h.start), int(min(h.end, uint32(frames)))
		if h.start >= uint32(frames) || end <= start {
			continue
		}
		key := sampleKey{start: start, end: end}
		if d, ok := shared[key]; ok {
			s.Data = d
			continue
		}
		total += end - start
		if total > budget {
			return nil, errf("sample headers cover %d frames of a %d frame chunk", total, frames)
		}
		d := make([]float32, end-start)
		if have24 {
			for j := range d {
				v := int32(int16(le16(raw.smpl[(start+j)*2:])))<<8 | int32(raw.sm24[start+j])
				d[j] = float32(v) / (1 << 23)
			}
		} else {
			for j := range d {
				d[j] = float32(int16(le16(raw.smpl[(start+j)*2:]))) / (1 << 15)
			}
		}
		shared[key] = d
		s.Data = d
	}
	if err := decodeOggJobs(jobs, compressedBudgetPerByte*int64(len(raw.smpl))+minSampleFrames); err != nil {
		return nil, err
	}
	for _, w := range waiting {
		s := &out[w.sample]
		s.Data = w.job.frames
		// The header rate wins over the stream's; the stream's fills in a
		// header without one.
		if p.shdr[w.sample].rate == 0 && w.job.rate > 0 {
			s.RateHz = w.job.rate
		}
	}
	return out, nil
}

// builder creates regions from zone pairs.
type builder struct {
	samples []sampleInfo
	info    *Info
	max     int
	regions int
	pairs   int
}

// region combines one instrument zone with one preset zone and appends the
// resulting region to pre, if the ranges intersect and the sample is usable.
func (b *builder) region(pre *synth.Preset, iz, pz *zone) error {
	b.pairs++
	if b.pairs > 64*b.max {
		return errf("preset and instrument zones pair into more than %d combinations", 64*b.max)
	}
	pkLo, pkHi := pz.zoneRange(genKeyRange)
	ikLo, ikHi := iz.zoneRange(genKeyRange)
	keyLo, keyHi := max(pkLo, ikLo), min(pkHi, ikHi)
	pvLo, pvHi := pz.zoneRange(genVelRange)
	ivLo, ivHi := iz.zoneRange(genVelRange)
	velLo, velHi := max(pvLo, ivLo), min(pvHi, ivHi)
	if keyLo > keyHi || velLo > velHi {
		return nil
	}

	si := int(iz.link)
	if si >= len(b.samples) {
		b.info.SkippedMissing++
		return nil
	}
	smp := &b.samples[si]
	if smp.rom {
		b.info.SkippedROM++
		return nil
	}
	n := len(smp.Data)
	if n == 0 {
		b.info.SkippedEmpty++
		return nil
	}

	// Offsets are instrument-only and relative to the sample.
	off := func(fine, coarse int) int {
		return int(instOnly(iz, fine)) + int(instOnly(iz, coarse))*32768
	}
	start := min(max(off(genStartAddrsOffset, genStartAddrsCoarseOffset), 0), n)
	end := min(max(n+off(genEndAddrsOffset, genEndAddrsCoarseOffset), 0), n)
	if end <= start {
		b.info.SkippedEmpty++
		return nil
	}
	loopStart := min(max(smp.loopStart+off(genStartloopAddrsOffset, genStartloopAddrsCoarseOffs), 0), n)
	loopEnd := min(max(smp.loopEnd+off(genEndloopAddrsOffset, genEndloopAddrsCoarseOffset), 0), n)

	var loop synth.RegionLoop
	switch instOnly(iz, genSampleModes) & 3 {
	case 1:
		loop = synth.RegionLoopContinuous
	case 3:
		loop = synth.RegionLoopSustain
	}
	if loopEnd <= loopStart {
		loop = synth.RegionLoopNone
	}

	root := smp.pitch
	if v := instOnly(iz, genOverridingRootKey); v >= 0 {
		root = int(v)
	}

	g := func(op int) int32 { return combine(iz, pz, op) }
	reg := synth.Region{
		KeyLo: uint8(keyLo), KeyHi: uint8(keyHi),
		VelLo: uint8(velLo), VelHi: uint8(velHi),
		Sample:  si,
		RootKey: uint8(root),
		Tune: float64(g(genCoarseTune))*100 + float64(g(genFineTune)) +
			float64(smp.correction),
		ScaleTuning:   float64(g(genScaleTuning)),
		FixedKey:      int(instOnly(iz, genKeynum)),
		FixedVelocity: int(instOnly(iz, genVelocity)),
		Loop:          loop,
		LoopStart:     loopStart, LoopEnd: loopEnd,
		Start: start, End: end,
		Attenuation: emuAttenuation * centibels(g(genInitialAttenuation)),
		Pan:         float64(g(genPan)) / 500,
		VolumeEnvelope: synth.DAHDSR{
			Delay: timecents(g(genDelayVolEnv)), Attack: timecents(g(genAttackVolEnv)),
			Hold: timecents(g(genHoldVolEnv)), Decay: timecents(g(genDecayVolEnv)),
			Release: timecents(g(genReleaseVolEnv)),
			Sustain: centibels(g(genSustainVolEnv)),
		},
		ModulationEnvelope: synth.DAHDSR{
			Delay: timecents(g(genDelayModEnv)), Attack: timecents(g(genAttackModEnv)),
			Hold: timecents(g(genHoldModEnv)), Decay: timecents(g(genDecayModEnv)),
			Release: timecents(g(genReleaseModEnv)),
			Sustain: 1 - float64(g(genSustainModEnv))/1000,
		},
		ConvexModAttack: true,
		ModulationLFO:   synth.LFO{Delay: timecents(g(genDelayModLFO)), Frequency: absCentsHz(g(genFreqModLFO))},
		VibratoLFO:      synth.LFO{Delay: timecents(g(genDelayVibLFO)), Frequency: absCentsHz(g(genFreqVibLFO))},
		FilterQ:         centibels(g(genInitialFilterQ)),
		ModEnvToPitch:   float64(g(genModEnvToPitch)),
		ModEnvToFilter:  float64(g(genModEnvToFilterFc)),
		ModLFOToPitch:   float64(g(genModLfoToPitch)),
		ModLFOToFilter:  float64(g(genModLfoToFilterFc)),
		ModLFOToVolume:  centibels(g(genModLfoToVolume)),
		VibLFOToPitch:   float64(g(genVibLfoToPitch)),
		KeyToVolHold:    float64(g(genKeynumToVolEnvHold)),
		KeyToVolDecay:   float64(g(genKeynumToVolEnvDecay)),
		KeyToModHold:    float64(g(genKeynumToModEnvHold)),
		KeyToModDecay:   float64(g(genKeynumToModEnvDecay)),
		ExclusiveClass:  int(instOnly(iz, genExclusiveClass)),
		ReverbSend:      float64(g(genReverbEffectsSend)) / 1000,
		ChorusSend:      float64(g(genChorusEffectsSend)) / 1000,
	}
	if fc := g(genInitialFilterFc); fc < genTable[genInitialFilterFc].hi {
		reg.FilterCutoff = absCentsHz(fc)
	}

	applyMods(&reg, iz.mods, pz.mods)

	b.regions++
	if b.regions > b.max {
		return errf("more than %d regions", b.max)
	}
	pre.Regions = append(pre.Regions, reg)
	return nil
}
