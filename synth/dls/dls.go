// Package dls loads Downloadable Sounds banks into a [synth.Wavetable].
//
// It follows the MMA Downloadable Sounds Level 1 (version 1.1b) and Level 2
// (version 2.2) specifications: a RIFF "DLS " form with a collection header
// (colh), a version (vers), a list of instruments (lins), a pool table (ptbl)
// and a wave pool (wvpl). A bank embedded in a RIFF MIDI file is loaded by
// passing the bytes of midi.RMI.DLS to [Load].
//
// # Structure
//
// Each instrument becomes one [synth.Preset] and each region of it one
// [synth.Region]; there is no pairing of zones, so the region count follows
// the file. The wave of a region is the pool table entry that its wave link
// (wlnk) names. Waves are 8-bit unsigned or 16-bit signed PCM; a stereo wave
// loads its first channel. A wave of another format, such as DLS Level 2
// ADPCM or floating point, loads empty and its regions are skipped.
//
// # Bank and program
//
// The bank of an instrument header (ulBank) holds the controller 0 (MSB) in
// bits 8 to 14 and the controller 32 (LSB) in bits 0 to 6; bit 31 marks a
// percussion kit. A kit has [synth.Preset.Bank] [synth.DrumBank] and the
// instrument number as program. A melodic instrument has the MSB as its
// bank, as the engine selects by the bank select MSB. A non-zero LSB with a
// non-zero MSB is kept as MSB*128+LSB, which the engine reaches only by
// exactly that bank select. A non-zero LSB with MSB 0 would collide with the
// bank of the same number as an MSB, so it is ignored and the instrument
// takes bank 0, where the first of equal programs wins.
//
// # Articulation
//
// Connection blocks of art1 and art2 chunks are summed per destination, as
// the specification asks, starting from the defaults of the specification.
// A region without its own lart or lar2 list uses the instrument's; a
// region connection replaces the instrument connection with the same
// source, control and destination and the rest of the instrument's still
// apply. Units are the 16.16 fixed point of the lScale field, so time cents,
// cents, and 0.1 percent are lScale/65536 and a gain in dB is
// lScale/655360.
//
//	Source   Destination      Region field
//	none     pitch            Tune, plus wsmp sFineTune
//	none     attenuation      Attenuation, dB; the wsmp gain is subtracted
//	none     pan              Pan, 0.1% units over 500
//	none     EG1 delay, attack, hold   VolumeEnvelope times, 2^(tc/1200) s
//	none     EG1 decay, release        VolumeEnvelope times scaled by 100/96
//	none     EG1 sustain      VolumeEnvelope.Sustain, 96 dB * (1 - level/1000)
//	none     EG2 delay, attack, hold, decay, release  ModulationEnvelope
//	none     EG2 sustain      ModulationEnvelope.Sustain, level/1000
//	none     LFO frequency, delay      ModulationLFO
//	none     vibrato frequency, delay  VibratoLFO
//	none     filter cutoff    FilterCutoff, absolute cents to Hz; 20 kHz or more is open
//	none     filter Q         FilterQ, 0.1 dB units to dB
//	none     chorus, reverb   ChorusSend, ReverbSend, 0.1% units over 1000
//	LFO      pitch            ModLFOToPitch, cents
//	LFO      attenuation      ModLFOToVolume, the negated scale in dB
//	LFO      filter cutoff    ModLFOToFilter, cents
//	vibrato  pitch            VibLFOToPitch, cents
//	EG2      pitch            ModEnvToPitch, cents
//	EG2      filter cutoff    ModEnvToFilter, cents
//	key      pitch            ScaleTuning, scale/128 cents per key
//	key      EG1/EG2 hold, decay   KeyToVolHold and the others, minus scale/128
//	velocity attenuation      none: the default curve of the engine, else modulators
//
// The EG1 decay and release of DLS are the time to fall the full range of
// 96 dB, while the engine's are the time to fall 100 dB. Both are converted
// to the same slope in dB per second, which multiplies the time by 100/96.
// The EG2 times are for the full range of 1 to 0 in both and are not scaled.
// A time that is not set is no time, 0 s. Times are limited to 8000 time
// cents and LFO frequencies to the SoundFont ranges.
//
// Key number scaling of an envelope time adds scale*key/128 time cents to
// the time; the engine scales the time of key 60 by 2^((60-key)*k/1200), so
// the constant part moves to key 60 and k is minus scale/128. A key number to
// pitch connection, which is 12800 cents by default, sets ScaleTuning.
//
// The polarity flags of a source apply to the unipolar sources (envelope,
// key number): bipolar maps 0 to 1 onto -1 to 1 and invert reverses it.
// The LFOs are bipolar whatever the flag says, and invert flips their sign.
//
// # Modulators
//
// A connection that is not one of the fixed fields above becomes one or
// more [synth.Modulator] values in [synth.Region.Modulators]. The source
// (usSource) and the control (usControl) become the two inputs, with the
// curve of their transform (linear, concave, convex or switch, as in
// SoundFont 2.04 section 8.2.1), the invert bit as Negative and the bipolar
// bit as Bipolar. The sources are velocity, key number, polyphonic and
// channel pressure, the pitch wheel, RPN 0 and the controllers 0 to 127. The
// scale (lScale/65536) is converted to the units of the destination: cents
// for pitch, cutoff and LFO frequency, time cents for the envelope times,
// 0.1 dB to dB for attenuation (positive is quieter, as in DLS), 0.1% to
// the pan range of -1 to 1 over 500 and to 0 to 1 over 1000 for the
// sends, 0.1 dB to dB for the filter Q, and the sustain levels as
// the fixed fields have them. The key number is 0 to 127 over 128 steps in
// DLS and over 127 in a modulator, so a key source scales the amount by
// 127/128.
//
// An LFO, vibrato or EG2 source with a control, such as the mod wheel
// controlling the LFO depth, is a modulator without a source whose amount
// input is the control, on the destination of the depth:
// [synth.ModDestModLFOToPitch], [synth.ModDestVibLFOToPitch],
// [synth.ModDestModLFOToFilter], [synth.ModDestModLFOToVolume] (the amount
// negated into a gain), [synth.ModDestModEnvToPitch] and
// [synth.ModDestModEnvToFilter]. Any other connection from EG1, EG2, the
// LFO or the vibrato LFO is a general modulator whose source is
// [synth.ModSourceVolEnv], [synth.ModSourceModEnv], [synth.ModSourceModLFO]
// or [synth.ModSourceVibLFO]: an LFO to pan, Q or a send, EG2 to
// attenuation or pan, an EG2 with a controller and the invert or bipolar
// flag, a curved source transform, or EG1 to anything but attenuation. The
// same sources work as a control. The LFOs are bipolar whatever the flag
// says, so only the invert flag applies to them. EG1 to attenuation of 96
// dB with no control and a linear transform is the engine's own volume
// envelope and makes no modulator.
//
// A non-linear output transform (transOutput) is applied to a connection
// with one 7 bit source, no control and neither the invert nor the bipolar
// bit as a [synth.ModInput.Table] of the shaped source, with the output
// transform applied after the source curve; otherwise it is not applied.
//
// The default connections are those of DLS Level 2.2 Tables 2, 5 and 6.
// The engine already applies most of them, as its own default modulation:
// velocity, CC 7 and CC 11 to attenuation (96 dB, inverted concave), CC 10
// to pan (bipolar, 50.8%), and the pitch wheel times RPN 0 to pitch
// (bipolar, 12800 cents). It also applies two defaults that DLS does not
// have, CC 1 to vibrato pitch at 50 cents and CC 91 and CC 93 to the sends
// at 20% (SoundFont 2.04 sections 8.4.3, 8.4.8 and 8.4.9). DLS sets the
// mod wheel to 0 cents in both levels and the sends to 100%, so every
// region without its own connection for one of these gets a modulator
// with the difference: -50 cents of CC 1 vibrato and 80% more of each send.
// A connection with the same source, control and destination as an engine
// default is not added again: when its shape is the same, the modulator
// has the difference of the scales and none is made for an equal scale;
// when the curve or polarity differs, a modulator with the default's shape
// and its negated amount cancels the default and the connection follows
// whole. The engine reads CC 1 over 127 and a modulator over 128, so the
// vibrato difference is off by at most 0.4 cents. A connection with a scale
// of 0 makes no modulator. DLS has no default velocity to cutoff, so every
// region sets [synth.Region.NoDefaultVelocityFilter]. A
// velocity to attenuation connection that differs from the default sets
// [synth.Region.NoDefaultVelocity] and carries its own modulator. The DLS
// Level 1 spelling of these gain defaults, the concave output transform
// with no source transform, is read as the Level 2 default.
//
// Not applied, and counted in [Info.IgnoredConnections]: EG1 to attenuation
// other than the engine's envelope (it would double it), a non-linear
// output transform of an envelope or LFO source, RPN 1 and 2, the LFO delay
// and any time destination from a source, key number as a destination (the key used for
// tuning and key scaling is not a modulator destination), the multichannel
// destinations, the EG1 shutdown time, a non-linear output transform that
// does not fit a Table and a transform shape past switch. A connection to no
// destination has no effect and is not counted. The default velocity to
// attenuation connection is the engine's own concave curve, an amplitude of
// (velocity/127)^2, which is 40*log10(127/velocity) dB over a range of 96
// dB.
//
// The LFOs of DLS are sine waves; the engine's are triangles.
// The default LFO frequency is 5 Hz and the delay 10 ms.
//
// # Samples
//
// The unity note (RootKey) and fine tune come from the wsmp of the region,
// else of the wave, else 60 and 0. A region wsmp wins as a whole, so a
// region with a wsmp and no loop does not loop. The first loop is used: a
// forward loop (WLOOP_TYPE_FORWARD) is [synth.RegionLoopContinuous] and a
// DLS Level 2 release loop (WLOOP_TYPE_RELEASE), which loops until note off
// and then plays through, is [synth.RegionLoopSustain]. The loop start and
// length are in frames of the wave; a loop outside the wave is clamped and
// one that is empty plays once. The gain of a wsmp (lGain, called
// lAttenuation in Level 1) is a gain in 1/655360 dB: a positive value
// lowers the attenuation of the region, which stops at 0 dB.
//
// A key group (usKeyGroup) becomes the ExclusiveClass. Two regions of one
// instrument with the same ranges, one linked to the left channel only and
// one to the right channel only (ulChannel 1 and 2), are a stereo pair: they
// pan hard left and hard right, and a pan connection moves them from there,
// with the sum limited to the range of the pan.
//
// # Leniency
//
// Structure is checked and a failure wraps [ErrFormat]: the RIFF DLS header,
// the colh chunk, chunk sizes within their lists, the sizes of the fixed
// records and the pool table size. Real files are sloppy in these ways, which
// are accepted:
//
//   - The RIFF size is ignored; a LIST size is honored.
//   - A missing pad byte after the final chunk of a list or file, and fewer
//     than eight stray bytes at the end of a list or of the file.
//   - Unknown chunks and lists anywhere, including the Level 2 dlid, cdl
//     and msyn chunks, and chunks in any order at the top level.
//   - A colh instrument count that differs from the number of instruments.
//   - A missing ptbl: the wave lists then count in file order. A missing
//     wvpl means no waves.
//   - A wave with a bad header, a missing fmt or data chunk or an unsupported
//     format, and a pool cue past the wave pool: these waves load empty and
//     their regions are skipped.
//   - A region with a velocity range of 0 to 0 plays at all velocities.
//   - A key or velocity range above 127 is cut to 127.
//   - A region without a wave link or with an index past the pool table is
//     skipped.
//   - Invalid loops play without looping.
package dls

import (
	"errors"
	"io"
	"sort"

	"github.com/BeatGlow/audio/synth"
)

// ErrFormat reports a malformed DLS file.
var ErrFormat = errors.New("dls: invalid DLS file")

// Info describes a loaded bank beyond what a [synth.Wavetable] holds.
type Info struct {
	Name         string // INFO INAM.
	Copyright    string // INFO ICOP.
	Comment      string // INFO ICMT.
	VersionMajor uint16 // vers, the high word of dwVersionMS; 0 if absent.
	VersionMinor uint16 // the low word of dwVersionMS.

	Instruments, Waves int // record counts.
	Regions            int // regions created.

	// IgnoredConnections counts articulation connection blocks, as they
	// stand in the file, that are not applied; see the package comment.
	IgnoredConnections int

	// Skipped counts regions that made no region.
	SkippedMissing     int // no wave link, or the index is not in the pool table.
	SkippedUnsupported int // the wave has an unsupported format.
	SkippedEmpty       int // the wave or the key or velocity range has no frames or values.
}

// LoadOptions limits what Load builds from an untrusted file.
type LoadOptions struct {
	// MaxRegions caps the regions of the file. Zero means 1<<16.
	MaxRegions int
}

const defaultMaxRegions = 1 << 16

// Load reads a DLS bank.
func Load(r io.Reader) (*synth.Wavetable, error) {
	wt, _, err := LoadWithOptions(r, LoadOptions{})
	return wt, err
}

// LoadWithOptions reads a DLS bank and describes it.
func LoadWithOptions(r io.Reader, opts LoadOptions) (*synth.Wavetable, Info, error) {
	var info Info
	if opts.MaxRegions <= 0 {
		opts.MaxRegions = defaultMaxRegions
	}
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, info, ioErr(err, "RIFF header")
	}
	if string(hdr[:4]) != "RIFF" || string(hdr[8:]) != "DLS " {
		return nil, info, errf("not a RIFF DLS file")
	}

	var (
		t                                  = &top{r: r}
		p                                  = &parser{maxRegions: opts.MaxRegions}
		insts                              []instrument
		ptbl, wvpl                         []byte
		haveColh, haveLins, haveTbl, haveW bool
	)
	for {
		id, size, ok, err := t.next()
		if err != nil {
			return nil, info, err
		}
		if !ok {
			break
		}
		switch id {
		case "colh", "vers", "ptbl", "LIST":
		default:
			if err := t.skip(id, size); err != nil {
				return nil, info, err
			}
			continue
		}
		body, err := t.body(id, size)
		if err != nil {
			return nil, info, err
		}
		switch id {
		case "colh":
			if len(body) < 4 {
				return nil, info, errf("colh chunk of %d bytes, want 4", len(body))
			}
			haveColh = true
		case "vers":
			if len(body) < 8 {
				return nil, info, errf("vers chunk of %d bytes, want 8", len(body))
			}
			info.VersionMajor, info.VersionMinor = le16(body[2:]), le16(body)
		case "ptbl":
			if haveTbl {
				return nil, info, errf("duplicate ptbl chunk")
			}
			haveTbl, ptbl = true, body
		case "LIST":
			if len(body) < 4 {
				return nil, info, errf("LIST chunk of %d bytes has no type", len(body))
			}
			kind, in := string(body[:4]), body[4:]
			switch kind {
			case "lins":
				if haveLins {
					return nil, info, errf("duplicate lins list")
				}
				haveLins = true
				if insts, err = parseLins(p, in); err != nil {
					return nil, info, err
				}
			case "wvpl":
				if haveW {
					return nil, info, errf("duplicate wvpl list")
				}
				haveW, wvpl = true, in
			case "INFO":
				if err := parseINFO(in, &info); err != nil {
					return nil, info, err
				}
			}
		}
	}
	if !haveColh {
		return nil, info, errf("file has no colh chunk")
	}
	info.IgnoredConnections = p.ignored

	wt, err := build(insts, ptbl, haveTbl, wvpl, &info)
	return wt, info, err
}

func parseINFO(b []byte, info *Info) error {
	cs, err := walk(b)
	if err != nil {
		return err
	}
	for _, c := range cs {
		switch c.id {
		case "INAM":
			info.Name = zstr(c.data)
		case "ICOP":
			info.Copyright = zstr(c.data)
		case "ICMT":
			info.Comment = zstr(c.data)
		}
	}
	return nil
}

func parseLins(p *parser, b []byte) ([]instrument, error) {
	cs, err := walk(b)
	if err != nil {
		return nil, err
	}
	var out []instrument
	for _, c := range cs {
		kind, in, ok := c.list()
		if !ok || kind != "ins " {
			continue
		}
		ins, err := p.parseInstrument(in)
		if err != nil {
			return nil, err
		}
		out = append(out, ins)
	}
	return out, nil
}

// build turns the parsed records into a wavetable.
func build(insts []instrument, ptbl []byte, haveTbl bool, wvpl []byte, info *Info) (*synth.Wavetable, error) {
	wt := &synth.Wavetable{Name: info.Name}
	cues, err := poolCues(ptbl, haveTbl, wvpl)
	if err != nil {
		return nil, err
	}
	waves, err := loadWaves(cues, wvpl)
	if err != nil {
		return nil, err
	}
	wt.Samples = make([]synth.SampleData, len(waves))
	for i := range waves {
		wt.Samples[i] = waves[i].SampleData
	}
	info.Instruments, info.Waves = len(insts), len(waves)

	wt.Presets = make([]synth.Preset, 0, len(insts))
	for i := range insts {
		wt.Presets = append(wt.Presets, buildPreset(&insts[i], waves, info))
	}
	sort.SliceStable(wt.Presets, func(i, j int) bool {
		a, c := wt.Presets[i], wt.Presets[j]
		if a.Bank != c.Bank {
			return a.Bank < c.Bank
		}
		return a.Program < c.Program
	})
	return wt, nil
}

// presetBank maps the bank of an instrument header onto a Preset.Bank.
func presetBank(bank uint32) uint16 {
	if bank&insDrums != 0 {
		return synth.DrumBank
	}
	msb, lsb := uint16(bank>>8&127), uint16(bank&127)
	if msb != 0 && lsb != 0 {
		return msb*128 + lsb
	}
	return msb
}
