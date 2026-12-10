package sfz

import (
	"errors"
	"io/fs"
	"math"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/synth"
)

// silenceDB is the attenuation of silence in the engine's envelope.
const silenceDB = 100.0

// groupRef is the group and off_by opcodes of the region at index.
type groupRef struct{ index, group, offBy int }

// conv reads the effective opcodes of one region: the region level, then
// group, master and global.
type conv struct {
	p    *parser
	ops  [4]map[string]string
	used map[string]bool
}

func (c *conv) get(name string) (string, bool) {
	for _, m := range c.ops {
		if v, ok := m[name]; ok {
			c.used[name] = true
			return v, true
		}
	}
	return "", false
}

// has reports whether name is set, without using it.
func (c *conv) has(name string) bool {
	for _, m := range c.ops {
		if _, ok := m[name]; ok {
			return true
		}
	}
	return false
}

func parseNum(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return math.Max(math.Min(v, 1e9), -1e9), true
}

// num reads a number, or def when it is not set or not valid.
func (c *conv) num(name string, def float64) float64 {
	s, ok := c.get(name)
	if !ok {
		return def
	}
	v, ok := parseNum(s)
	if !ok {
		bump(&c.p.l.info.Invalid, name)
		return def
	}
	return v
}

// keyFromSample is pitch_keycenter=sample: the key center comes from the
// sample file.
const keyFromSample = -1 << 20

// note reads a key as a number or a note name, and pitch_keycenter also as
// sample, which gives keyFromSample.
func (c *conv) note(name string, def int) int {
	s, ok := c.get(name)
	if !ok {
		return def
	}
	if name == "pitch_keycenter" && strings.EqualFold(strings.TrimSpace(s), "sample") {
		return keyFromSample
	}
	v, ok := parseNote(s)
	if !ok {
		bump(&c.p.l.info.Invalid, name)
		return def
	}
	return v
}

// keyed reads lokey, hikey or pitch_keycenter, which key also sets: the
// nearest level that sets either wins, and within one level the opcode
// itself wins over key. A region's key=36 thus beats a group's lokey.
func (c *conv) keyed(name string, def int) int {
	for _, m := range c.ops {
		_, own := m[name]
		_, key := m["key"]
		if !own && !key {
			continue
		}
		one := &conv{p: c.p, used: c.used}
		one.ops[0] = m
		if key {
			def = one.note("key", def)
		}
		return one.note(name, def)
	}
	return def
}

// parseNote parses 60, -1 or a name: a letter a-g, an optional # or b, and
// an octave, with c4 as 60.
func parseNote(s string) (int, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, false
	}
	if v, ok := parseNum(s); ok {
		return int(math.Round(v)), true
	}
	semis := map[byte]int{'c': 0, 'd': 2, 'e': 4, 'f': 5, 'g': 7, 'a': 9, 'b': 11}
	n, ok := semis[s[0]]
	if !ok {
		return 0, false
	}
	s = s[1:]
	if s != "" && (s[0] == '#' || s[0] == 'b') {
		if s[0] == '#' {
			n++
		} else {
			n--
		}
		s = s[1:]
	}
	oct, err := strconv.Atoi(s)
	if err != nil || oct < -10 || oct > 20 {
		return 0, false
	}
	return (oct+1)*12 + n, true
}

// flush converts the region being read, if any, and appends it.
func (p *parser) flush() error {
	if p.sec == secCurve {
		p.sec = secNone
		p.endCurve()
		return nil
	}
	if p.sec != secRegion {
		return nil
	}
	p.sec = secNone
	c := &conv{p: p, used: map[string]bool{}}
	for i := range c.ops {
		c.ops[i] = p.ops[3-i]
	}
	err := p.region(c)
	p.ops[3] = nil
	return err
}

func clamp(v, lo, hi float64) float64 { return math.Max(math.Min(v, hi), lo) }

// region converts the effective opcodes into a region of the preset.
func (p *parser) region(c *conv) error {
	info := &p.l.info
	name, _ := c.get("sample")
	name = strings.TrimSpace(name)
	if name == "" {
		info.SkippedEmpty++
		return nil
	}
	if strings.HasPrefix(name, "*") {
		info.SkippedGenerated++
		bump(&info.Unsupported, "sample=*")
		return nil
	}
	// SFZ has no velocity to cutoff default; fil_veltrack, when set, is a
	// modulator.
	//
	// SFZ scales velocity and controllers by value/127, "the note's
	// velocity / 127" (sfzformat.com vel2 opcodes, tag S), and sforzando
	// 1.982, sfizz and liquidsfz play pitch_veltrack=1200 at velocity 127
	// and pitch_oncc1=1200 at CC 127 at 1200.0 cents (tag W).
	//
	// sforzando 1.982 does not apply CC 11 by default: CC 11 at 64 and at 0
	// leave the level at 0.00 dB (tag C: matches the sforzando render;
	// liquidsfz agrees, sfizz 1.2.3 applies it), so NoDefaultExpression is
	// set.
	//
	// Nor does it apply a CC 1 vibrato: a plain region at CC 1 = 127 stays
	// at 0.0 cents (tag W: sforzando 1.982, sfizz and liquidsfz renders), so
	// NoDefaultModWheel is set.
	r := synth.Region{
		VelHi: 127, KeyHi: 127, FixedKey: -1, FixedVelocity: -1,
		NoDefaultVelocityFilter: true, NoDefaultExpression: true, NoDefaultModWheel: true,
		FullScaleInputs: true,
	}
	if c.has("key") {
		c.used["key"] = true
	}
	lo := c.keyed("lokey", 0)
	hi := c.keyed("hikey", 127)
	root := c.keyed("pitch_keycenter", 60)
	vlo := int(c.num("lovel", 0))
	vhi := int(c.num("hivel", 127))
	if lo < 0 || hi < 0 || lo > 127 || lo > hi || vlo > vhi || vlo > 127 || vhi < 0 {
		info.SkippedRange++
		return nil
	}
	r.KeyLo, r.KeyHi = uint8(max(lo, 0)), uint8(min(hi, 127))
	r.VelLo, r.VelHi = uint8(max(vlo, 0)), uint8(min(vhi, 127))
	if root != keyFromSample {
		r.RootKey = uint8(min(max(root, 0), 127))
	}
	r.ScaleTuning = c.num("pitch_keytrack", 100)
	r.Tune = clamp(c.num("tune", 0), -1e5, 1e5) + 100*clamp(c.num("transpose", 0), -1000, 1000)

	// amplitude=0 and end=-1 make a region that does not play: "A region
	// which does not play is still triggered" (sfzformat.com end, tag S),
	// and sforzando 1.982, sfizz and liquidsfz cut the group of its off_by
	// with it (tag W: the 1 kHz region is silent after the silent region's
	// note at 0.5 s).
	// Such a region is kept without a sample when it has a group, which is
	// all it can do, and skipped otherwise.
	amp := c.num("amplitude", 100)
	mute := amp <= 0
	if mute {
		amp = 100
	}
	// volume: "range is -144.6 to 6" (sfzformat.com), a gain up to +6 dB.
	gain := c.num("volume", 0) + 20*math.Log10(amp/100)
	if gain > 6 {
		bump(&info.Approximated, "volume>6dB")
	}
	r.Attenuation, r.Boost = clamp(-gain, -6, 144), true
	r.Pan = clamp(c.num("pan", 0)/100, -1, 1)

	// The sample.
	file := strings.ReplaceAll(name, `\`, "/")
	entry := p.l.sample(joinPath(joinPath(p.rootDir, p.defaultPath), file))
	switch err := entry.err; {
	case errors.Is(err, errLimit):
		return err
	case errors.Is(err, fs.ErrNotExist):
		info.SkippedMissing++
		return nil
	case err != nil:
		info.SkippedUndecodable++
		return nil
	}
	frames := len(p.l.wt.Samples[entry.index].Data)
	r.Sample = entry.index
	if root == keyFromSample {
		// sfzformat.com: the key center from the file's metadata, or MIDI
		// note 0 when it has none.
		root = 0
		if entry.sampler != nil && entry.sampler.UnityNote >= 0 {
			root = entry.sampler.UnityNote
		}
		r.RootKey = uint8(root)
	}
	p.width(c, &r, entry.right)

	r.Start = int(clamp(c.num("offset", 0), 0, float64(frames)))
	r.End = frames
	if c.has("end") {
		if end := c.num("end", -1); end < 0 {
			mute = true
		} else {
			r.End = int(clamp(end+1, 0, float64(frames)))
		}
	}
	if r.End <= r.Start {
		info.SkippedEmpty++
		return nil
	}

	p.loop(c, &r, frames, entry.sampler)
	p.envelopes(c, &r)
	p.effects(c, &r)
	p.offMode(c, &r)
	p.filter2(c, &r)
	r.Selection = p.selection(c)
	filter := r.FilterCutoff > 0
	p.flexEnvelopes(c, &r, filter)
	p.velocity(c, &r, filter)
	p.keytrack(c, &r, filter)
	p.bend(c, &r)
	p.ccModulators(c, &r, filter)
	p.crossfades(c, &r)
	p.randomness(c, &r, frames)
	p.ariaLFOs(c, &r, filter)
	p.ariaEQ(c, &r)
	p.ariaVars(c, &r)

	var ref groupRef
	ref.group = int(clamp(c.num("group", 0), 0, 1<<30))
	ref.offBy = int(clamp(c.num("off_by", 0), 0, 1<<30))
	if mute {
		if ref.group == 0 {
			info.SkippedEmpty++
			return nil
		}
		r.Sample, r.Stereo = -1, false
	}
	if p.l.info.Regions >= p.l.opts.MaxRegions {
		return errf("more than %d regions", p.l.opts.MaxRegions)
	}
	if ref.group != 0 || ref.offBy != 0 {
		ref.index = len(p.preset.Regions)
		p.refs = append(p.refs, ref)
	}

	// Everything not read is reported.
	seen := map[string]bool{}
	for _, m := range c.ops {
		for k := range m {
			if c.used[k] || seen[k] || silent(k) {
				continue
			}
			seen[k] = true
			bump(&info.Unsupported, k)
		}
	}
	info.Regions++
	p.preset.Regions = append(p.preset.Regions, r)
	return nil
}

// maxWidth is the guard of the width opcode, as a fraction (1000 percent).
const maxWidth = 10

// width makes a region of a stereo sample play its two channels as linked
// voices, mixed by width (percent, default 100). sfzformat.com says ARIA
// and Sforzando do not clamp the range, so the value is kept; only a guard
// of -1000 to 1000 percent bounds it. The mix is linear, the left output
// (1+w)/2 L + (1-w)/2 R, as sforzando 1.982 plays it (tag C: matches the
// sforzando render, which liquidsfz shares and sfizz does not; width 0, 50
// and 200: the left channel's 1 kHz at -6.02, -2.50 and +3.52 dB, the
// right channel's 250 Hz in the left output at -6.02, -12.04 and -6.02 dB,
// re width=100). pan on a stereo sample is "the relative amplitude of one
// channel respect the other" (sfzformat.com pan, tag S): each output keeps
// its own channel at the gain of a mono voice at that pan (tag C: matches
// the sforzando render; pan=50: left -5.33 dB, right +2.32 dB, no leak).
// At width 100 each channel plays at the level of a centred mono region
// (tag W: sforzando 1.982, sfizz and liquidsfz renders). width has no
// meaning for a mono sample.
func (p *parser) width(c *conv, r *synth.Region, right int) {
	w := clamp(c.num("width", 100)/100, -maxWidth, maxWidth)
	if right < 0 {
		return
	}
	r.Stereo, r.SampleRight, r.Width = true, right, w
}

// randomness reads the note delay and the per-note random ranges. As in
// ARIA, the random opcodes are unipolar: a value in [0, v] is added at note
// on. delay_ccN adds seconds to the delay at note on.
func (p *parser) randomness(c *conv, r *synth.Region, frames int) {
	r.Delay = c.secs("delay")
	r.DelayRandom = synth.RandomRange{Hi: c.secs("delay_random")}
	p.noteOnDelay(c, r)
	r.PitchRandom = synth.RandomRange{Hi: clamp(c.num("pitch_random", 0), 0, 9600)}
	r.GainRandom = synth.RandomRange{Hi: clamp(c.num("amp_random", 0), 0, 24)}
	r.StartRandom = synth.RandomRange{Hi: clamp(c.num("offset_random", 0), 0, float64(frames))}
}

// loop sets the loop of the region. As on sfzformat.com, the first loop
// stored in the sample file, if any, gives the default points and makes
// loop_continuous the default mode; loop_start and loop_end override its
// points. The engine plays every loop forward, so a file loop of another
// direction is approximated.
func (p *parser) loop(c *conv, r *synth.Region, frames int, sampler *media.SamplerInfo) {
	var file *media.Loop
	if sampler != nil && len(sampler.Loops) > 0 {
		file = &sampler.Loops[0]
	}
	mode, set := c.get("loop_mode")
	mode = strings.ToLower(strings.TrimSpace(mode))
	hasPoints := c.has("loop_start") || c.has("loop_end")
	if !set {
		mode = "no_loop"
		if hasPoints || file != nil {
			mode = "loop_continuous"
		}
	}
	defStart, defEnd := 0.0, float64(frames-1)
	if file != nil {
		// The file's end is exclusive; loop_end is inclusive.
		defStart, defEnd = float64(file.Start), float64(file.End-1)
	}
	start := int(clamp(c.num("loop_start", defStart), 0, float64(frames)))
	end := int(clamp(c.num("loop_end", defEnd)+1, 0, float64(frames)))
	switch mode {
	case "no_loop":
	case "one_shot":
		// "the sample will play from start to end, ignoring note off"
		// (sfzformat.com loop_mode, tag S); sforzando 1.982, sfizz and
		// liquidsfz play the whole sample after a note off at 0.1 s (tag
		// W).
		r.OneShot = true
	case "loop_continuous":
		r.Loop = synth.RegionLoopContinuous
	case "loop_sustain":
		r.Loop = synth.RegionLoopSustain
	default:
		bump(&p.l.info.Invalid, "loop_mode")
	}
	if r.Loop != synth.RegionLoopNone {
		if end-start < 2 {
			r.Loop = synth.RegionLoopNone
		} else {
			r.LoopStart, r.LoopEnd = start, end
		}
	}
	if r.Loop != synth.RegionLoopNone && file != nil && file.Mode != media.LoopForward {
		bump(&p.l.info.Approximated, "loop("+file.Mode.String()+")")
	}
}

// secs reads a time, 0 to 100 seconds.
func (c *conv) secs(name string) float64 { return clamp(c.num(name, 0), 0, 100) }

// egParams are the six values of an SFZ envelope at one velocity.
type egParams struct{ delay, attack, hold, decay, sustain, release float64 }

// eg reads the envelope with the prefix, such as "ampeg_", without the
// modulation of the velocity and controller opcodes.
func (c *conv) eg(prefix string) egParams {
	var e egParams
	e.delay = clamp(c.num(prefix+"delay", 0), 0, 100)
	e.attack = clamp(c.num(prefix+"attack", 0), 0, 100)
	e.hold = clamp(c.num(prefix+"hold", 0), 0, 100)
	e.decay = clamp(c.num(prefix+"decay", 0), 0, 100)
	e.sustain = clamp(c.num(prefix+"sustain", 100), 0, 100)
	e.release = clamp(c.num(prefix+"release", 0), 0, 100)
	return e
}

// envelopes sets the volume and modulation envelopes.
func (p *parser) envelopes(c *conv, r *synth.Region) {
	e := c.eg("ampeg_")
	atten := silenceDB
	if e.sustain > 0 {
		atten = math.Min(-20*math.Log10(e.sustain/100), silenceDB)
	}
	// The decay and release shapes are sforzando's (tag C: matches the
	// sforzando render; sfizz and liquidsfz decay exponentially with other
	// constants), see synth.VolumeCurveARIA.
	r.VolumeCurve = synth.VolumeCurveARIA
	r.VolumeEnvelope = synth.DAHDSR{
		Delay: e.delay, Attack: e.attack, Hold: e.hold, Decay: e.decay, Release: e.release, Sustain: atten,
	}

	first := len(r.Modulators)
	p.egModulators(c, r, "ampeg_", e, ampDests, true)
	p.ampegDynamic(c, r, first)

	pd := c.num("pitcheg_depth", 0)
	fd := c.num("fileg_depth", 0)
	r.ModEnvToPitch = clamp(pd, -1e5, 1e5)
	r.ModEnvToFilter = clamp(fd, -1e5, 1e5)
	if v := c.num("pitcheg_vel2depth", 0); v != 0 {
		p.add(r, synth.Modulator{Source: velInput, Dest: synth.ModDestModEnvToPitch, Amount: clamp(v, -1e5, 1e5)})
	}
	if v := c.num("fileg_vel2depth", 0); v != 0 {
		p.add(r, synth.Modulator{Source: velInput, Dest: synth.ModDestModEnvToFilter, Amount: clamp(v, -1e5, 1e5)})
	}
	pActive := pd != 0 || c.has("pitcheg_vel2depth") && c.num("pitcheg_vel2depth", 0) != 0 || c.hasCC("pitcheg_depth")
	fActive := fd != 0 || c.has("fileg_vel2depth") && c.num("fileg_vel2depth", 0) != 0 || c.hasCC("fileg_depth")
	prefix := "pitcheg_"
	if !pActive {
		prefix = "fileg_"
	} else if fActive && c.hasEGShape("fileg_") {
		bump(&p.l.info.Approximated, "fileg_*")
	}
	if pActive || fActive {
		m := c.eg(prefix)
		// The decay and release are the exponentials of the amplitude
		// envelope, on the level (tag C: matches the sforzando render;
		// sforzando 1.982 renders of pitcheg_decay=1 with sustain 0 and 50,
		// and of pitcheg_release=1: 704, 88 and 6.6 cents of 1200 at 0.05,
		// 0.25 and 0.5 s; 672 and 603 at 0.1 and 0.25 s toward 600; 699, 88
		// and 6.6 at 0.05, 0.25 and 0.5 s after the note off).
		r.ModulationCurve = synth.VolumeCurveARIA
		r.ModulationEnvelope = synth.DAHDSR{
			Delay: m.delay, Attack: m.attack, Hold: m.hold, Decay: m.decay, Release: m.release, Sustain: m.sustain / 100,
		}
		p.egModulators(c, r, prefix, m, modDests, false)
	}
	c.useAllExceptCC("pitcheg_")
	c.useAllExceptCC("fileg_")
}

// lfo reads the delay, frequency, fade and depth of the SFZ v1 LFO with the
// prefix. The LFO is a sine: the lfoN_wave page says "the SFZ1 LFOs in ARIA
// use the sine" (tag S), and sforzando 1.982 plays pitchlfo_freq=1
// pitchlfo_depth=1200 as 1200 sin(2 pi t): 477, 862, 1115, 1199 cents at
// 1/16 to 4/16 s (tag W: sfizz and liquidsfz renders are sines too). The
// fade grows the depth linearly from the end of the delay (tag W: sforzando
// 1.982 reaches 57, 155 and -277 cents at 1/16, 3/16 and 5/16 s with
// pitchlfo_fade=1 at 2 Hz, 0.0625, 0.1875 and 0.3125 of 848, and sfizz and
// liquidsfz renders grow alike).
func (c *conv) lfo(prefix string) (l synth.LFO, depth float64) {
	l = synth.LFO{
		Delay: c.secs(prefix + "delay"), Frequency: clamp(c.num(prefix+"freq", 0), 0, 1000),
		Wave: synth.LFOSine, Fade: c.secs(prefix + "fade"),
	}
	return l, clamp(c.num(prefix+"depth", 0), -1e5, 1e5)
}

// effects sets the filter and the LFOs.
func (p *parser) effects(c *conv, r *synth.Region) {
	info := &p.l.info
	typ, _ := c.get("fil_type")
	typ = strings.ToLower(strings.TrimSpace(typ))
	cutoff := c.num("cutoff", 0)
	q := c.num("resonance", 0)
	r.FilterResonance = synth.FilterResonanceSFZ
	if ft, stages, ok := p.filterType("fil_type", typ); ok {
		r.FilterType, r.FilterStages = ft, stages
	} else {
		cutoff = 0
	}
	if cutoff > 0 && cutoff < 20000 {
		r.FilterCutoff = cutoff
		r.FilterQ = clamp(q, 0, 96)
	}

	al, adepth := c.lfo("amplfo_")
	fl, fdepth := c.lfo("fillfo_")
	r.ModLFOToVolume, r.ModLFOToFilter = adepth, fdepth
	aActive := adepth != 0 || c.hasCC("amplfo_depth")
	fActive := fdepth != 0 || c.hasCC("fillfo_depth")
	switch {
	case fActive:
		r.ModulationLFO = fl
		if aActive && al != fl {
			bump(&info.Approximated, "amplfo_*")
		}
	case aActive:
		r.ModulationLFO = al
	}
	pl, pdepth := c.lfo("pitchlfo_")
	if pdepth != 0 || c.hasCC("pitchlfo_depth") {
		r.VibratoLFO = pl
		r.VibLFOToPitch = pdepth
	}
	c.useAllExceptCC("amplfo_")
	c.useAllExceptCC("fillfo_")
	c.useAllExceptCC("pitchlfo_")
}

// assignClasses turns group and off_by into exclusive classes.
func (p *parser) assignClasses() {
	if len(p.refs) == 0 {
		return
	}
	parent := map[int]int{}
	find := func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	add := func(x int) {
		if _, ok := parent[x]; !ok {
			parent[x] = x
		}
	}
	linked := map[int]bool{}
	for _, ref := range p.refs {
		if ref.offBy == 0 {
			continue
		}
		add(ref.offBy)
		linked[ref.offBy] = true
		if ref.group != 0 {
			add(ref.group)
			linked[ref.group] = true
			parent[find(ref.group)] = find(ref.offBy)
		}
	}
	classes := map[int]int{}
	for _, ref := range p.refs {
		id := ref.group
		if id == 0 {
			id = ref.offBy
		}
		if !linked[id] {
			continue
		}
		root := find(id)
		if classes[root] == 0 {
			classes[root] = len(classes) + 1
		}
		p.preset.Regions[ref.index].ExclusiveClass = classes[root]
	}
}
