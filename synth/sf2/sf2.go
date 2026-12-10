// Package sf2 loads SoundFont 2 banks into a [synth.Wavetable].
//
// It follows the SoundFont 2.04 specification: a RIFF "sfbk" file with an
// INFO list, an sdta list with 16-bit "smpl" and optional "sm24" sample
// data, and a pdta list of preset, instrument and sample records. The SF3
// extension with Ogg Vorbis samples is described below.
//
// # Conversion
//
// Every preset zone is combined with every instrument zone of its
// instrument whose key and velocity ranges intersect, and each pair becomes
// one [synth.Region]. The instrument's global zone gives defaults for its
// zones; an instrument value is absolute and the preset value is added to it
// (section 9.4), then the sum is clamped to the range of section 8.1.3.
// Values are converted to the physical units of [synth.Region]:
//
//   - Times in timecents become seconds, 2^(tc/1200); the raw value -32768
//     in an instrument zone means exactly zero seconds.
//   - Absolute cents become Hz, 8.176 * 2^(c/1200). A filter cutoff of 13500
//     cents or more is the open filter and becomes 0 Hz.
//   - Centibels become dB (divided by 10). The volume envelope sustain is the
//     attenuation in dB; the modulation envelope sustain, given in 0.1
//     percent units, becomes the fraction 1 - sustain/1000.
//   - Pan -500..500 becomes -1..1; effects sends 0..1000 become 0..1.
//   - Offsets, with their coarse parts of 32768 frames, are relative to the
//     start of the sample. Loop points are made relative as well.
//   - Tune is coarse*100 + fine + the sample's pitch correction in cents.
//     The root key is overridingRootKey, else the sample's original pitch,
//     with 60 for an invalid original pitch.
//   - Sample modes 1 and 3 become continuous and sustain loops; 0 and the
//     reserved 2 play once.
//
// Linked stereo samples (left and right types) are loaded as separate mono
// samples and regions use them as the zones give them; a stereo font plays
// as hard panned mono voices.
//
// # SF3
//
// SF3 is the MuseScore and FluidSynth extension of the format: ifil major
// version 3 and a sample type with bit 0x10 set, whose smpl bytes are one
// complete Ogg Vorbis stream. The extension has no published specification;
// this follows the layout of MS General 0.1 (ifil 3.1, MIT licensed) and the
// description in FluidSynth's SoundFont loader. Load accepts it, and
// also a version 2 file with compressed samples, and:
//
//   - For a compressed sample, shdr start and end are the byte range
//     [start, end) of the stream in smpl. The loop points are decoded frames
//     counted from the start of the stream, not absolute positions. Offset
//     generators and regions count decoded frames. Uncompressed samples of
//     a SF3 file keep the SoundFont 2 meaning, in sample points.
//   - Each stream is decoded with the registered Ogg container and Vorbis
//     codec to float32, all at load time, with a bounded pool of workers.
//     A stereo stream contributes its first (left) channel; SF3 stores
//     linked stereo samples as separate mono streams. Samples are not
//     resampled: the sample rate is the shdr value, and the rate of the
//     stream only when the header has none.
//   - A stream decodes to at most 512 frames per compressed byte, and all
//     streams together to at most 16 frames per byte of the smpl chunk (MS
//     General 0.1 needs 4.6) plus 64K frames. Headers with the same byte
//     range share one decode. A stream that does not decode wraps
//     [ErrFormat].
//
// # Modulators
//
// The pmod and imod modulators are converted to [synth.Region.Modulators]
// (SoundFont 2.04 sections 8.2 to 8.5 and 9.5). The engine applies the
// default modulator set of section 8.4 itself, and the region modulators add
// to it.
//
//   - The modulators of an instrument's global zone apply to each of its
//     zones; a local modulator with the same source, destination, amount
//     source and transform replaces the global one.
//   - A modulator of a preset zone adds to those of the instrument
//     (section 9.5), with its own amount, also when it has the identity of a
//     default modulator. Preset global zones work as instrument global zones.
//   - An instrument modulator with the identity of a default modulator
//     replaces that default. It becomes a modulator whose amount is the new
//     amount minus the default amount. The default velocity to attenuation
//     curve is not a modulator in the engine: with amount 0 the region gets
//     NoDefaultVelocity and no modulator.
//   - Amounts are converted to the units of the destination as in the
//     conversion above, including the factor for initialAttenuation. The
//     destinations are the generators initialFilterFc, initialFilterQ,
//     initialAttenuation, pan, the effects sends, the LFO and envelope
//     routings to pitch, filter and volume, freqModLFO, freqVibLFO, the
//     delay, attack, hold, decay, sustain and release of both envelopes,
//     fineTune and coarseTune (as pitch), and startAddrsOffset and
//     startAddrsCoarseOffset (as the sample start).
//   - Sources are none, note on velocity, key, poly pressure, channel
//     pressure, pitch wheel and its sensitivity, and the continuous
//     controllers, with the curve type, direction and polarity.
//
// A record that cannot be converted is skipped and counted in
// [Info.UnsupportedModulators]: a destination of another modulator (link),
// a destination generator without a modulator destination, the absolute
// value transform, a reserved curve type or an undefined source, and the
// controllers that section 8.2.1 forbids as sources (0, 6, 32, 38, 98 to
// 101 and 120 to 127). A modulator with a zero amount, or with no source,
// has no effect and is not added to the region. At most 128 modulators are
// kept per zone and for the preset side of a region.
//
// # Leniency
//
// Structure is strict: the chunk order INFO, sdta, pdta, the nine pdta
// chunks in order, record sizes and index ranges are checked and a failure
// wraps [ErrFormat]. Real files are sloppy in these ways, which are accepted:
//
//   - The RIFF size is ignored; a LIST size is honored.
//   - A missing pad byte after the final chunk of a list or file.
//   - Fewer than eight stray bytes at the end of a list.
//   - Unknown chunks at the top level and in INFO, sdta and after the pdta
//     chunks, and unknown LIST types between the three lists.
//   - Missing isng and INAM, an odd smpl size (the last byte is dropped) and
//     an sm24 chunk shorter than the sample data (it is ignored).
//   - Empty phdr, inst or shdr chunks, which mean no presets, instruments or
//     samples, and missing terminal records in pbag, ibag, pmod, imod, pgen
//     and igen, where the last zone runs to the end of the list.
//   - A sample with an end past the sample data is cut to the data, and one
//     with a zero or negative length loads as an empty sample; its zones are
//     skipped. A zero sample rate becomes 44100.
//   - Generators in positions the specification forbids are ignored.
//   - Invalid loops (end not after start) play without looping.
package sf2

import (
	"errors"
	"io"
	"sort"

	"github.com/BeatGlow/audio/synth"
)

// ErrFormat reports a malformed SoundFont file.
var ErrFormat = errors.New("sf2: invalid SoundFont file")

// Info describes a loaded bank beyond what a [synth.Wavetable] holds.
type Info struct {
	Name         string // INAM.
	VersionMajor uint16 // ifil.
	VersionMinor uint16
	Engine       string // isng, the target sound engine.
	Copyright    string // ICOP.
	Comment      string // ICMT.

	Presets, Instruments, Samples int // record counts without terminals.
	Regions                       int // regions created.

	// Modulators counts the modulator records in pmod and imod; the
	// all-zero terminal records are not counted. AppliedModulators is the
	// part that the loader converts to [synth.Modulator] values, and
	// UnsupportedModulators the part it cannot represent, which is skipped.
	// UnsupportedModulatorKinds counts the latter by reason, such as
	// "linked modulator" or "destination delayModLFO"; it is nil when none.
	Modulators, AppliedModulators, UnsupportedModulators int
	UnsupportedModulatorKinds                            map[string]int

	// Skipped counts preset and instrument zone pairs, with intersecting
	// ranges, that made no region.
	SkippedMissing int // the instrument or sample index does not exist.
	SkippedROM     int // the sample is in ROM, which a file cannot hold.
	SkippedEmpty   int // the sample or its playback range has no frames.
}

// LoadOptions limits what Load builds from an untrusted file.
type LoadOptions struct {
	// MaxRegions caps the regions created. Zero means 1<<16. Whatever the
	// value, a file may also create no more than regionsPerBag regions for
	// each preset or instrument zone record it holds, plus a small
	// allowance, so that a few KB of zone data cannot pair into hundreds
	// of MB of regions.
	MaxRegions int
}

const (
	defaultMaxRegions = 1 << 16
	// regionsPerBag and regionsBase bound the regions by the size of the
	// zone data. A normal bank makes about one region per zone record;
	// FluidR3_GM, with 16912 regions, loads under both limits.
	regionsPerBag = 16
	regionsBase   = 256
)

// Load reads a SoundFont 2 bank.
func Load(r io.Reader) (*synth.Wavetable, error) {
	wt, _, err := LoadWithOptions(r, LoadOptions{})
	return wt, err
}

// LoadWithOptions reads a SoundFont 2 bank and describes it.
func LoadWithOptions(r io.Reader, opts LoadOptions) (*synth.Wavetable, Info, error) {
	var info Info
	if opts.MaxRegions <= 0 {
		opts.MaxRegions = defaultMaxRegions
	}
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, info, ioErr(err, "RIFF header")
	}
	if string(hdr[:4]) != "RIFF" || string(hdr[8:]) != "sfbk" {
		return nil, info, errf("not a RIFF sfbk file")
	}

	top := &scope{r: r, left: -1}
	var (
		stage int // 0 INFO, 1 sdta, 2 pdta, 3 done.
		raw   sdta
		hydra *pdta
	)
	for stage < 3 {
		id, size, ok, err := top.next()
		if err != nil {
			return nil, info, err
		}
		if !ok {
			return nil, info, errf("file ends before the %s list", [...]string{"INFO", "sdta", "pdta"}[stage])
		}
		if id != "LIST" {
			if err := top.skip(id, size); err != nil {
				return nil, info, err
			}
			continue
		}
		kind, in, err := top.enterList(size)
		if err != nil {
			return nil, info, err
		}
		want := [...]string{"INFO", "sdta", "pdta"}[stage]
		switch kind {
		case "INFO", "sdta", "pdta":
			if kind != want {
				return nil, info, errf("%s list where %s is required", kind, want)
			}
		default:
			if err := top.skipList(size); err != nil {
				return nil, info, err
			}
			continue
		}
		switch kind {
		case "INFO":
			err = parseINFO(in, &info)
		case "sdta":
			raw, err = parseSDTA(in)
		case "pdta":
			hydra, err = parsePDTA(in)
		}
		if err != nil {
			return nil, info, err
		}
		if err := top.leave(size); err != nil {
			return nil, info, err
		}
		stage++
	}

	wt, err := build(hydra, raw, &info, opts)
	return wt, info, err
}

// mixGain is the gain of the mix of a SoundFont bank, so that it plays at
// the absolute level of FluidSynth 2.6.2 at its default synth.gain 0.2 (C:
// the SoundFont 2.04 specification sets no output level, so it matches the
// FluidSynth render; measured 2.53 dB below the engine default 0.32 on
// single, panned, CC10, stereo-pair and three-voice renders at velocity 127
// and 64 and CC7 default and 127).
const mixGain = 0.239

// build turns the parsed records into a wavetable.
func build(p *pdta, raw sdta, info *Info, opts LoadOptions) (*synth.Wavetable, error) {
	wt := &synth.Wavetable{Name: info.Name, Gain: mixGain}
	samples, err := loadSamples(p, raw)
	if err != nil {
		return nil, err
	}
	wt.Samples = make([]synth.SampleData, len(samples))
	for i := range samples {
		wt.Samples[i] = samples[i].SampleData
	}

	nPresets, nInst := max(len(p.phdr)-1, 0), max(len(p.inst)-1, 0)
	info.Presets, info.Instruments, info.Samples = nPresets, nInst, len(samples)
	countMods(info, p.pmod, p.imod)

	instZones := make([][]zone, nInst)
	instDone := make([]bool, nInst)
	limit := min(opts.MaxRegions, regionsBase+regionsPerBag*(len(p.pbag)+len(p.ibag)))
	b := &builder{samples: samples, info: info, max: limit}

	wt.Presets = make([]synth.Preset, 0, nPresets)
	for i := range nPresets {
		h := p.phdr[i]
		pre := synth.Preset{Name: h.name, Bank: h.bank, Program: uint8(min(h.program, 127))}
		pzones := zones(p.pbag, h.bag, p.phdr[i+1].bag, p.pgen, p.pmod, genInstrument)
		for pi := range pzones {
			pz := &pzones[pi]
			ii := int(pz.link)
			if ii >= nInst {
				info.SkippedMissing++
				continue
			}
			if !instDone[ii] {
				instDone[ii] = true
				instZones[ii] = zones(p.ibag, p.inst[ii].bag, p.inst[ii+1].bag, p.igen, p.imod, genSampleID)
			}
			iz := instZones[ii]
			for zi := range iz {
				if err := b.region(&pre, &iz[zi], pz); err != nil {
					return nil, err
				}
			}
		}
		wt.Presets = append(wt.Presets, pre)
	}
	sort.SliceStable(wt.Presets, func(i, j int) bool {
		a, c := wt.Presets[i], wt.Presets[j]
		if a.Bank != c.Bank {
			return a.Bank < c.Bank
		}
		return a.Program < c.Program
	})
	info.Regions = b.regions
	return wt, nil
}

// defaultVelocityAttenuation is the default velocity to attenuation
// modulator of section 8.4.1.
var defaultVelocityAttenuation = modRec{src: 0x0502, dest: genInitialAttenuation, amount: 960}

// defaultModulators is the default modulator set of section 8.4. The pan
// amount is 500, not the 1000 of section 8.4.6: the engine pans CC 10 over
// the full width as the references do (see synth.panOfCC), which is amount
// 500, so an override is taken against that.
var defaultModulators = [...]modRec{
	defaultVelocityAttenuation,
	{src: 0x0102, dest: genInitialFilterFc, amount: -2400},          // velocity to filter cutoff.
	{src: 0x000d, dest: genVibLfoToPitch, amount: 50},               // channel pressure to vibrato.
	{src: 0x0081, dest: genVibLfoToPitch, amount: 50},               // mod wheel to vibrato.
	{src: 0x020e, dest: genFineTune, amount: 12700, amtSrc: 0x0010}, // pitch wheel by sensitivity.
	{src: 0x0587, dest: genInitialAttenuation, amount: 960},         // channel volume.
	{src: 0x028a, dest: genPan, amount: 500},                        // pan.
	{src: 0x058b, dest: genInitialAttenuation, amount: 960},         // expression.
	{src: 0x00db, dest: genReverbEffectsSend, amount: 200},          // reverb send.
	{src: 0x00dd, dest: genChorusEffectsSend, amount: 200},          // chorus send.
}
