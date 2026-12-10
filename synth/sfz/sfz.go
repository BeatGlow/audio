// Package sfz loads SFZ instruments into a [synth.Wavetable].
//
// It follows the SFZ format documentation (sfzformat.com): the SFZ v1 core
// opcodes plus the common ARIA and SFZ v2 headers and opcode names. An SFZ
// file is text; its samples are separate audio files that are read from the
// same [fs.FS] and decoded with the media package. The package does not
// register any container or codec. Callers import the bundles they need,
// for example:
//
//	import (
//		_ "github.com/BeatGlow/audio/media/codec/all"
//		_ "github.com/BeatGlow/audio/media/container/all"
//	)
//
// A sample that cannot be decoded because its format is not registered
// skips the regions that use it, see [Info.SkippedUndecodable].
//
// One SFZ file makes one [synth.Preset], at bank 0 program 0 unless
// [LoadOptions] say otherwise. [LoadMap] builds a bank of several files.
//
// # Syntax
//
// Headers are <control>, <global>, <master>, <group> and <region>. A header
// resets the levels below it, and a region inherits the opcodes of the
// global, master and group sections before it, with the lower level winning.
// A <curve> header (curve_index and the points v000 to v127) defines a curve
// for the _curvecc opcodes; it must come before the regions that use it. The
// <effect>, <midi> and other headers are skipped and reported.
//
// Comments are // to the end of the line and /* */ blocks. #define $NAME
// value defines a variable that replaces $NAME in the lines after it, and
// #include "file" reads another file as if its text were in place, relative
// to the including file and within the file system. The default_path
// opcode of <control> prefixes sample paths. An opcode value runs to the
// next opcode or header, so a sample path may contain spaces; a path with a
// space followed by something that looks like name= cannot be written.
// Opcode names are matched in lower case. Back slashes in paths are
// separators.
//
// Sample paths are relative to the directory of the file given to Load,
// also for regions in an included file. A sample or included file that is
// not found with the exact case is looked up ignoring case.
//
// # Conversion
//
// Every <region> makes one [synth.Region] in physical units:
//
//	sample                    Sample, decoded once and shared by all regions
//	lokey, hikey, key         KeyLo, KeyHi (note numbers or names such as c4, f#3, db-1; c4 is 60)
//	lovel, hivel              VelLo, VelHi
//	pitch_keycenter, key      RootKey (default 60; pitch_keycenter=sample reads the file's unity note, else 0)
//	pitch_keytrack            ScaleTuning in cents per key (default 100)
//	tune, transpose           Tune in cents, tune + 100*transpose
//	volume, amplitude         Attenuation in dB: -volume - 20 log10(amplitude/100); gain above 0 dB is clamped
//	pan                       Pan, -100..100 to -1..1
//	width                     Width of a stereo sample, percent to a fraction (default 1), not clamped, a linear channel mix
//	offset, end               Start, End (end is the last frame, inclusive)
//	loop_mode                 Loop: no_loop, one_shot (OneShot), loop_continuous, loop_sustain
//	loop_start, loop_end      LoopStart, LoopEnd (the SFZ end frame is inclusive)
//	ampeg_*                   VolumeEnvelope (sustain in percent becomes dB of attenuation), VolumeCurveARIA
//	pitcheg_*, fileg_*        ModulationEnvelope, with pitcheg_depth and fileg_depth in cents, ModulationCurve VolumeCurveARIA
//	fil_type, cutoff, resonance  FilterType, FilterCutoff (Hz), FilterQ (dB)
//	fil2_type, cutoff2, resonance2  Filter2, the second filter after the first
//	fil2_veltrack, fil2_keytrack    velocity and key to second cutoff Modulators
//	varNN_*                   ARIA variables, as Modulators on a target
//	amplfo_*                  ModulationLFO with ModLFOToVolume (dB), a sine with delay and fade
//	fillfo_*                  ModulationLFO with ModLFOToFilter (cents), a sine with delay and fade
//	pitchlfo_*                VibratoLFO with VibLFOToPitch (cents), a sine with delay and fade
//	group, off_by             ExclusiveClass
//	off_mode, off_time        OffMode (fast, normal, time) and OffTime in seconds
//	pitch                     the same as tune (cents)
//	set_ccN, set_hdccN (<control>)  Preset.Controllers, N up to 127
//	trigger, seq_length, seq_position, lorand, hirand, sw_*, locc, hicc, rt_decay   Selection
//	amp_veltrack, amp_velcurve_N   a velocity to attenuation Modulator
//	fil_veltrack, pitch_veltrack   velocity to cutoff and pitch Modulators
//	*eg_vel2*                 velocity to envelope Modulators
//	amp_keytrack, fil_keytrack     key to attenuation and cutoff Modulators
//	*_oncc, *_cc              controller Modulators
//	bend_up, bend_down        a pitch wheel Modulator
//	delay, delay_random       Delay, DelayRandom in seconds (delay_ccN adds seconds at note on; a note off during the delay cancels the note unless it is one_shot)
//	pitch_random              PitchRandom in cents
//	amp_random                GainRandom in dB, unipolar on the spec's page; here it adds gain (louder), a design choice
//	offset_random             StartRandom in frames
//	xfin_*, xfout_*, xf_*curve   crossfade Modulators on the attenuation
//	gain_ccN                  a controller Modulator, as volume_onccN
//	egN_*                     ARIA flexible envelopes, see below
//	lfoN_*                    the ARIA LFOs, see below
//
// The loop_mode default is no_loop; with loop_start or loop_end, or a loop
// stored in the sample file (a WAVE smpl or AIFF sustain loop), but no
// loop_mode it is loop_continuous. The first stored loop gives the default
// loop_start and loop_end, which the opcodes override; both channels of a
// stereo sample use it. The engine loops forward only, so a stored
// alternating or backward loop is counted as approximated. A continuous
// loop without points loops the whole sample. Stored loops are read from
// files that can seek.
//
// # Selection
//
// Regions are not skipped for their conditions. trigger (attack, release,
// first, legato, release_key, which starts at the key's note off even while a pedal holds the note), seq_length and seq_position,
// lorand and hirand, sw_lokey and sw_hikey with sw_last and sw_default,
// sw_down, sw_up, sw_previous, locc and hicc for each controller 0 to 127,
// and rt_decay go to [synth.Region.Selection], which the engine evaluates.
// sw_last and sw_default without sw_lokey or sw_hikey are reported.
//
// # Modulation
//
// Modulators are added to [synth.Region.Modulators], on top of the engine's
// default modulation. Their sources are the note on velocity, the key, the
// controllers 0 to 127 and the ARIA extended numbers 128 (pitch bend), 129
// (channel aftertouch), 130 (polyphonic aftertouch), 131 (note on velocity)
// and 133 (note number), 135 and 136 (unipolar and bipolar random, drawn per
// note and voice from the engine's seeded generator), 137 (alternate: 0, 1, 0,
// 1 at each note on of the channel) and 140 and 141 (the signed and absolute
// key distance in semitones from the previous note on of the channel). The key
// distance is not normalized: the opcode value is the amount per semitone, so
// pitch_oncc140=100 slides a legato interval in cents. Its curve and
// smooth/step forms are not read, and it is not usable in the crossfade and
// quantized (volume-style table) opcodes, which stay reported. 132 (note off
// velocity) and 134 (note gate) have no source.
//
// Velocity: the engine's velocity curve is 40 log10(127/v) dB, which is the
// SFZ default, a gain of (v/127)^2, so the regions that keep amp_veltrack=100
// and no amp_velcurve_N use it. Any other amp_veltrack or any amp_velcurve_N
// sets [synth.Region.NoDefaultVelocity] and adds a velocity to attenuation
// modulator whose table is the attenuation -20 log10(gain) dB, at most 100,
// divided by its largest value, and whose amount is that largest value. The
// gain is (1-|t|)+|t|g(v) for t = amp_veltrack/100, with g(v) = (v/127)^2 or
// the curve through the amp_velcurve_N points, linear between them and with
// (0, 0) and (127, 1) where not given. A negative t uses g(127-v). With
// amp_veltrack=0 there is no velocity modulator at all. fil_veltrack and
// pitch_veltrack are linear in the velocity, in cents at 127. The
// ampeg_vel2*, pitcheg_vel2* and fileg_vel2* opcodes are modulators of the
// matching note on destinations: times in timecents, evaluated as
// 1200 log2 of the time in seconds, at least 1 ms, minus that of the base
// time; sustains in dB of attenuation or as a fraction. pitcheg_vel2depth
// and fileg_vel2depth are linear.
//
// Key: amp_keytrack (dB of gain per key, from amp_keycenter, default key
// 60) is attenuation, and fil_keytrack (cents per key, from fil_keycenter)
// is cutoff, both as bipolar tables on the key.
//
// CC 11 (expression) does nothing by default, as in sforzando
// ([synth.Region.NoDefaultExpression]); amplitude_oncc11 or volume_oncc11
// can apply it.
//
// Controllers: name_onccN and the spellings name_ccN and nameccN (as in
// ampeg_attackcc1) for volume (dB, with the sign reversed to attenuation),
// amplitude (a gain factor of percent times the controller, as attenuation), pan,
// tune, pitch, cutoff, resonance, pitchlfo_depth, fillfo_depth,
// amplfo_depth, pitcheg_depth, fileg_depth, offset, gain (as volume), and the delay, attack,
// hold, decay, sustain and release of ampeg_, pitcheg_ and fileg_. Controller
// opcodes of the time and sustain destinations are tables like the vel2
// ones. name_curveccN picks a curve, either a <curve> with that curve_index
// or the predefined 0 (linear), 1 (bipolar linear), 2 (inverted) and 3
// (inverted bipolar); a curve below 0 makes a bipolar input. An unknown
// curve is reported and the controller stays linear. name_smoothccN and
// name_stepccN are read and ignored, counted as approximated.
//
// bend_up and bend_down (cents, default 200 and -200) add a pitch wheel
// modulator for the difference from 200 and -200. The engine bends by the
// RPN range of the channel, 2 semitones by default, so the result is exact
// while the range stays at the default and none is added when the opcodes
// match the default.
//
// The filter opcodes cutoff, resonance, fil_veltrack, fil_keytrack and
// cutoff_oncc act only when the region has a filter, that is a cutoff below
// 20000 Hz; otherwise they are reported as unsupported by name. A
// fil_veltrack of 0, the SFZ default, adds no modulator.
//
// # Filter types and the second filter
//
// fil_type and fil2_type play lpf_2p, hpf_2p, bpf_2p, brf_2p, lpf_1p and
// hpf_1p as they are. The state variable forms (lpf_2p_sv and the like)
// play as the two pole filter of the same response and bpf_1p and brf_1p as
// the two pole ones; these are approximated and counted by value
// (fil_type=bpf_1p). lpf_4p and hpf_4p are the two pole filter twice in
// series, as sforzando plays them, and lpf_6p and hpf_6p, counted as
// approximated, three times. Other types (apf_1p, pkf_2p, comb, pink, lsh, hsh, peq)
// are unsupported: the filter is left off and the value counted. The second
// filter exists with a cutoff2 below 20000 Hz. fil2_veltrack, fil2_keytrack
// (with fil2_keycenter), cutoff2_onccX, resonance2_onccX, and the
// lfoN_cutoff2, lfoN_resonance2, egN_cutoff2 and egN_resonance2 opcodes,
// with their _onccX forms, modulate it; without cutoff2 they are not read.
//
// # ARIA variables
//
// varNN_onccX is a controller (shaped by varNN_curveccX) times its value,
// and varNN_mod, add by default or mult, sums or multiplies them. A
// varNN_<target> (pitch, tune, volume, pan, cutoff, resonance, cutoff2,
// resonance2) adds the variable times the opcode value to the target. In
// add one Modulator per controller is made. In mult of two controllers one
// Modulator takes them as Source and AmountSource, in controller number
// order; more than two cannot be multiplied by a Modulator, so the later
// ones are dropped and counted as "varNN_mod=mult>2". Other targets
// (amplitude, and the rest) are reported by name.
//
// # ARIA LFOs
//
// The ARIA lfoN generators (N is 1 to 16, spelled lfo1 or lfo01) make
// [synth.Region.LFOs], where lfoN is index N-1, and modulators that read
// them with [synth.ModSourceLFO]. lfoN_wave (0 triangle, 1 sine, 2 pulse of
// 75 percent, 3 square, 4 pulse of 25 percent, 5 pulse of 12.5 percent, the pulses and square from 1 to 0,
// 6 ramp up, 7 ramp down, 12 sample and hold, which draws twice per cycle), lfoN_freq (Hz, at most
// 1000), lfoN_delay and lfoN_fade (seconds) and lfoN_phase (0 to 1, the
// start phase) set the generator. The default wave is the triangle, as the
// sfzformat.com prose says of ARIA, although its table lists 1 (sine). The destinations are lfoN_pitch (cents),
// lfoN_volume (dB), lfoN_pan (percent), lfoN_cutoff (cents) and
// lfoN_resonance (dB), each with the LFO as source. A destination's
// _onccX form is a modulator with the controller as the amount source, so
// the depth is the opcode value times the controller, added to the depth of
// the plain opcode. lfoN_amplitude (percent) multiplies the gain by
// depth times the LFO, as sforzando does; its _onccX forms add percent to
// the depth. lfoN_freq_onccX adds Hz to the frequency of LFO N, and
// lfoN_freq_lfoM, with its _onccX form, adds Hz times the output of LFO M
// to the frequency of LFO N, through [synth.ModDestLFOFrequency]. The
// cutoff and resonance destinations need a filter, as the cutoff opcode
// does.
//
// lfoN_delay_onccX and lfoN_fade_onccX add seconds, and lfoN_phase_onccX
// cycles, to the generator at note on, from the controller value of that
// moment, and egN_timeX_onccY (seconds), egN_levelX_onccY and
// egN_shapeX_onccY do the same to a point of an envelope. A point the
// envelope does not have is ignored. These change a copy for the voice.
// The controller opcodes of ampeg_attack, ampeg_hold and ampeg_decay take
// the controller value at the start of their stage, and those of
// ampeg_release the value at note off, as in sforzando; ampeg_delay and
// ampeg_sustain take it at note on. ampeg_dynamic=1 makes the delay follow
// the controller during the delay too, an attack or hold under way play
// the rest of the stage at the new time, and a decay or release under way
// continue from its level at the new rate, as in sforzando. The
// sustain level keeps its note on value, as in sforzando, sfizz and
// liquidsfz, although the sfzformat.com page says it is recalculated.
//
// Not applied, and reported by name: lfoN_wave values other than the ones above, lfoN_count,
// lfoN_steps and lfoN_stepX, lfoN_smooth, lfoN_offset, lfoN_ratio,
// lfoN_scale, lfoN_width, lfoN_decim,
// lfoN_bitred, lfoN_depth_lfoM, lfoN_depthadd_lfoM, and the smooth and step
// controller forms.
//
// # Equalizer
//
// The bands eq1 to eq8 (the specification defines three) make
// [synth.Region.EQ], a chain of peaking bands after the filters. eqN_freq
// (Hz, 0 to 30000, default 50, 500 and 5000 for the first three bands),
// eqN_bw (octaves, 0.001 to 4, default 1) and eqN_gain (dB, -96 to 24,
// default 0) set a band. eqN_freq_onccX, eqN_bw_onccX and eqN_gain_onccX,
// eqN_vel2freq (Hz at full velocity) and eqN_vel2gain (dB) are modulators of
// the band with [synth.ModDestEQFrequency], [synth.ModDestEQBandwidth] and
// [synth.ModDestEQGain]. So are the generator destinations lfoN_eqMfreq,
// lfoN_eqMbw and lfoN_eqMgain and egN_eqMfreq, egN_eqMbw and egN_eqMgain,
// with their _onccX forms. eqN_type (shelves) and other eqN opcodes are
// reported.
//
// # Approximations
//
// These are applied but differ from SFZ; [Info.Approximated] counts them.
//
//   - Envelope times and sustains moved by more than one of vel2 and
//     controller opcodes combine as timecents or dB, not as seconds or
//     percent.
//   - name_smoothccN and name_stepccN are ignored.
//   - pitcheg_* and fileg_* share the one modulation envelope of the region.
//     With both depths set, the envelope shape of pitcheg is used for both.
//   - amplfo_* and fillfo_* share the modulation LFO. With both depths set,
//     the rate, delay and fade of fillfo are used for both.
//   - fil_type values that the engine has no filter for play as the nearest
//     one, listed above; others play without a filter.
//   - A group with off_by makes an ExclusiveClass: the group and the groups
//     it is cut by or cuts form one class and cut each other on the same
//     channel, so a group that only some of them cut also cuts back.
//   - A stereo sample is kept as two mono samples, left and right, and its
//     region plays both as linked voices of one note (see [synth.Region.Stereo]),
//     mixed linearly by width as sforzando does. width is not clamped, as
//     sfzformat.com says of ARIA (a guard of -1000 to 1000 applies), default
//     100: 0 plays the mono mix in both outputs and a negative value swaps
//     the channels. pan is a balance of the two outputs. A file with more
//     than two channels is averaged to mono, and width has no effect on a
//     mono sample. A stereo note takes two voices of the polyphony.
//   - off_mode applies to the voices cut by an off_by group: fast is the
//     engine's 5 ms fade, normal the release (for an amplitude egN its own
//     release stage) and time a fade over off_time, which like the release is
//     the time for 100 dB (an amplitude egN fades linearly in amplitude over
//     off_time instead). An absent off_mode is fast, not ARIA's time with
//     6 ms, which is the same sound; off_time without off_mode=time is ignored.
//   - set_ccN values are set on a channel at each program change that selects
//     the preset (and at power on), and again by Reset All Controllers for
//     modulation, expression and the pedals, which it resets. A set_cc for
//     volume or pan replaces the channel's value at the program change.
//
// # Unsupported opcodes
//
// Every other opcode, including the controller forms of the ones that
// are not listed above (such as pitchlfo_freq_oncc), controller numbers
// without a source (132, 134 and above 141), hdcc forms, the parts of lfoN listed
// above, the egN opcodes that are not listed above (egN_dynamic, egN_loop
// and egN_curveX),
// note_offset and sw_vel, is not applied and is counted in [Info.Unsupported] by name
// for each region it affects, with the unknown headers. A set_cc above 127
// is reported as "set_cc". Also unsupported: width_onccN (the spread is fixed
// at note on), and sustain_lo, sustain_cc and the
// other pedal opcodes (the pedals are resolved per channel by the synth, not
// per region). A
// trigger other than the four above is reported as "trigger=value".
//
// # Leniency
//
// A bad number uses the default and is counted in [Info.Invalid]. A region
// without a sample, with an empty key or velocity range, a missing or
// undecodable sample, or an empty playback range is skipped and counted.
// A region with end=-1 or amplitude=0 does not play; with a group it is
// kept to cut the regions with that off_by, otherwise it is skipped. A
// file that makes no regions is an error. Syntax errors that wrap
// [ErrFormat] are an unterminated header, an include that is not found or
// that leaves the file system, and the limits of [LoadOptions].
package sfz

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// ErrFormat reports a malformed SFZ file or one beyond the limits.
var ErrFormat = errors.New("sfz: invalid SFZ file")

// Info describes a load beyond what a [synth.Wavetable] holds.
type Info struct {
	Files        int // SFZ files read, including includes.
	Regions      int // regions created.
	Samples      int // distinct sample files decoded.
	SampleFrames int // frames stored for them: a stereo file counts both channels.

	// Unsupported counts, by name, the opcodes that are not applied, once
	// for each region they apply to, and the headers that are skipped, as
	// "<name>". A trigger that is not attack is "trigger=value". At most
	// 256 names are kept; others count under "(other)".
	Unsupported map[string]int
	// Approximated counts, by name, the conversions that are applied
	// approximately, see the package documentation.
	Approximated map[string]int
	// Invalid counts the opcodes whose value was not a valid number or
	// name and gave the default.
	Invalid map[string]int

	SkippedEmpty       int // no sample, an empty playback range, or end=-1 or amplitude 0 without a group.
	SkippedRange       int // an empty key or velocity range.
	SkippedGenerated   int // sample=*name, a generator.
	SkippedMissing     int // the sample file does not exist or leaves the file system.
	SkippedUndecodable int // the sample could not be decoded.
}

// LoadOptions limits and places what Load builds from untrusted input.
type LoadOptions struct {
	// Context is used to decode samples. Nil means context.Background.
	Context context.Context
	// Bank and Program place the preset. They are not used by LoadMap.
	Bank    uint16
	Program uint8
	// Name is the preset name; empty means the file name without extension.
	Name string
	// MaxRegions caps the regions of the whole load. Zero means 1<<16.
	MaxRegions int
	// MaxSampleFrames caps the frames of all distinct samples, counting
	// each channel of a stereo file, 4 bytes each in memory. Zero means 1<<26 (256 MiB).
	MaxSampleFrames int
	// MaxIncludeDepth caps nested #include. Zero means 8.
	MaxIncludeDepth int
}

const (
	defaultMaxRegions = 1 << 16
	defaultMaxFrames  = 1 << 26
	defaultMaxDepth   = 8

	maxFileBytes  = 16 << 20 // one SFZ file.
	maxTotalBytes = 64 << 20 // all SFZ files of a load.
	maxIncludes   = 1024
	maxVariables  = 4096
	maxExpanded   = 1 << 20 // a line after variable replacement.
	maxScopeOps   = 1024    // distinct opcodes in one header level.
	maxNames      = 256     // distinct names in a report.
)

// Entry is one file of a [LoadMap].
type Entry struct {
	Name    string // path of the SFZ file in the file system.
	Bank    uint16
	Program uint8
}

// Load reads the SFZ file name from fsys.
func Load(fsys fs.FS, name string) (*synth.Wavetable, error) {
	wt, _, err := LoadWithOptions(fsys, name, LoadOptions{})
	return wt, err
}

// LoadWithOptions reads the SFZ file name from fsys and describes it.
func LoadWithOptions(fsys fs.FS, name string, opts LoadOptions) (*synth.Wavetable, Info, error) {
	l := newLoader(fsys, opts)
	if err := l.loadFile(name, opts.Bank, opts.Program, opts.Name); err != nil {
		return nil, l.info, err
	}
	return l.finish(), l.info, nil
}

// LoadMap reads several SFZ files into one wavetable, one preset each, for
// example a General MIDI set with a file per program. A sample used by
// several files is decoded once. Two entries may not share a bank and
// program. opts.Bank, opts.Program and opts.Name are not used; the limits
// apply to the whole map.
func LoadMap(fsys fs.FS, entries []Entry, opts LoadOptions) (*synth.Wavetable, Info, error) {
	l := newLoader(fsys, opts)
	seen := map[[2]int]bool{}
	for _, e := range entries {
		k := [2]int{int(e.Bank), int(e.Program)}
		if seen[k] {
			return nil, l.info, fmt.Errorf("%w: bank %d program %d is mapped twice", ErrFormat, e.Bank, e.Program)
		}
		seen[k] = true
		if err := l.loadFile(e.Name, e.Bank, e.Program, ""); err != nil {
			return nil, l.info, err
		}
	}
	return l.finish(), l.info, nil
}

// finish sorts the presets like the sf2 loader does and fills the totals.
func (l *loader) finish() *synth.Wavetable {
	sort.SliceStable(l.wt.Presets, func(i, j int) bool {
		a, b := l.wt.Presets[i], l.wt.Presets[j]
		if a.Bank != b.Bank {
			return a.Bank < b.Bank
		}
		return a.Program < b.Program
	})
	for _, e := range l.samples {
		if e.err == nil {
			l.info.Samples++
		}
	}
	l.info.SampleFrames = l.frames
	if len(l.wt.Presets) == 1 {
		l.wt.Name = l.wt.Presets[0].Name
	}
	return l.wt
}

// presetName is the file name without directory and extension.
func presetName(name string) string {
	base := path.Base(name)
	return strings.TrimSuffix(base, path.Ext(base))
}

// bump counts name in m, keeping at most maxNames distinct names.
func bump(m *map[string]int, name string) {
	if *m == nil {
		*m = map[string]int{}
	}
	if _, ok := (*m)[name]; !ok && len(*m) >= maxNames {
		name = "(other)"
	}
	(*m)[name]++
}
