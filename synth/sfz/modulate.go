package sfz

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// maxModulators caps the modulators of one region.
const maxModulators = 256

// maxCurves caps the distinct <curve> headers of one file.
const maxCurves = 256

// tableLen is the length of a modulator table, one value per 7 bit input.
const tableLen = 128

// curve is an SFZ <curve>: 128 values over the controller range, each in
// -1 to 1.
type curve struct{ v [tableLen]float64 }

func (cv *curve) bipolar() bool {
	for _, x := range cv.v {
		if x < 0 {
			return true
		}
	}
	return false
}

// table is the curve as a modulator table. A curve that goes below 0 is
// stored as (v+1)/2 and flagged bipolar, which the engine maps back.
func (cv *curve) table() ([]float32, bool) {
	bip := cv.bipolar()
	t := make([]float32, tableLen)
	for i, x := range cv.v {
		if bip {
			x = (x + 1) / 2
		}
		t[i] = float32(x)
	}
	return t, bip
}

// builtinCurve returns the predefined curves 0 to 3: linear, bipolar
// linear, inverted linear and inverted bipolar linear. The bipolar curves
// are 0 at 64: sforzando 1.982 plays volume=-12 volume_oncc1=12
// volume_curvecc1=1 at -24.00, -12.00 and 0.00 dB at CC 0, 64 and 127
// (tag C: matches the sforzando render), so they are linear from -1 at 0 to
// 0 at 64 and from there to 1 at 127 (the values between are extrapolated).
func builtinCurve(n int) (*curve, bool) {
	if n < 0 || n > 3 {
		return nil, false
	}
	cv := &curve{}
	for i := range cv.v {
		x := float64(i) / (tableLen - 1)
		b := float64(i-64) / 64
		if i > 64 {
			b = float64(i-64) / 63
		}
		switch n {
		case 0:
			cv.v[i] = x
		case 1:
			cv.v[i] = b
		case 2:
			cv.v[i] = 1 - x
		case 3:
			cv.v[i] = -b
		}
	}
	return cv, true
}

// fromPoints builds a curve from the given points: linear between them
// and constant beyond the first and last.
func fromPoints(pts map[int]float64) *curve {
	idx := make([]int, 0, len(pts))
	for i := range pts {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	cv := &curve{}
	for i := range cv.v {
		k := sort.SearchInts(idx, i)
		switch {
		case k < len(idx) && idx[k] == i:
			cv.v[i] = pts[i]
		case k == 0:
			cv.v[i] = pts[idx[0]]
		case k == len(idx):
			cv.v[i] = pts[idx[len(idx)-1]]
		default:
			a, b := idx[k-1], idx[k]
			f := float64(i-a) / float64(b-a)
			cv.v[i] = pts[a] + f*(pts[b]-pts[a])
		}
	}
	return cv
}

// curveFor finds the curve with the SFZ index n among the headers read so
// far and the predefined ones.
func (p *parser) curveFor(n int) (*curve, bool) {
	if cv, ok := p.curves[n]; ok {
		return cv, true
	}
	return builtinCurve(n)
}

// endCurve builds the <curve> that was being read.
func (p *parser) endCurve() {
	ops := p.curveOps
	p.curveOps = nil
	info := &p.l.info
	idx, ok := parseNum(ops["curve_index"])
	if !ok || idx < 0 || idx > 1<<20 {
		bump(&info.Invalid, "curve_index")
		return
	}
	pts := map[int]float64{}
	for name, val := range ops {
		if len(name) < 2 || name[0] != 'v' {
			continue
		}
		n, err := strconv.Atoi(name[1:])
		if err != nil || n < 0 || n >= tableLen {
			continue
		}
		x, ok := parseNum(val)
		if !ok {
			bump(&info.Invalid, name)
			continue
		}
		pts[n] = clamp(x, -1, 1)
	}
	if len(pts) == 0 {
		return
	}
	if _, ok := p.curves[int(idx)]; !ok && len(p.curves) >= maxCurves {
		bump(&info.Unsupported, "(curve limit)")
		return
	}
	if p.curves == nil {
		p.curves = map[int]*curve{}
	}
	p.curves[int(idx)] = fromPoints(pts)
}

// shaped is a modulator input table with the amount that scales it.
type shaped struct {
	table   []float32
	amount  float64
	bipolar bool
}

// shapedTable turns d, the wanted change at each 7 bit input, into a table
// and an amount: amount times the table value is d. A change that has one
// sign is stored as 0 to 1 and a signed amount; one that has both signs is
// stored as (d/max+1)/2 for a bipolar input with the largest absolute change as
// the amount. It returns false when d is zero everywhere.
func shapedTable(d func(i int) float64) (shaped, bool) {
	var v [tableLen]float64
	m := 0.0
	pos, neg := false, false
	for i := range v {
		v[i] = d(i)
		m = math.Max(m, math.Abs(v[i]))
		pos = pos || v[i] > 1e-9
		neg = neg || v[i] < -1e-9
	}
	if m < 1e-9 {
		return shaped{}, false
	}
	s := shaped{table: make([]float32, tableLen), amount: m}
	switch {
	case !neg:
	case !pos:
		s.amount = -m
	default:
		s.bipolar = true
	}
	for i, x := range v {
		switch {
		case s.bipolar:
			s.table[i] = float32((x/m + 1) / 2)
		default:
			s.table[i] = float32(math.Abs(x) / m)
		}
	}
	return s, true
}

func linShape(i int) float64 { return float64(i) / (tableLen - 1) }

// add appends a modulator unless the region has too many.
func (p *parser) add(r *synth.Region, m synth.Modulator) {
	if len(r.Modulators) >= maxModulators {
		bump(&p.l.info.Unsupported, "(modulator limit)")
		return
	}
	r.Modulators = append(r.Modulators, m)
}

// quant adds a modulator for a quantity f(x) that depends non linearly on
// the amount x added to its base, where x is amount times shape(i) at input
// i of src. It reports whether the modulator changes anything.
func (p *parser) quant(r *synth.Region, dest synth.ModDest, src synth.ModSource, cc uint8, shape func(int) float64, amount float64, f func(float64) float64) bool {
	base := f(0)
	s, ok := shapedTable(func(i int) float64 { return f(amount*shape(i)) - base })
	if !ok {
		return false
	}
	p.add(r, synth.Modulator{
		Source: synth.ModInput{Source: src, CC: cc, Table: s.table, Bipolar: s.bipolar},
		Dest:   dest, Amount: s.amount,
	})
	return true
}

// velInput is the note on velocity, linear.
var velInput = synth.ModInput{Source: synth.ModSourceVelocity}

// names lists the opcode names set at any level, sorted.
func (c *conv) names() []string {
	set := map[string]bool{}
	for _, m := range c.ops {
		for k := range m {
			set[k] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type ccKind uint8

const (
	ccOn ccKind = iota
	ccCurve
	ccSmooth
	ccStep
)

// splitCC splits an opcode such as cutoff_oncc74, cutoff_cc74, ampeg_attackcc1
// or cutoff_curvecc74 into the base opcode, the controller and the kind.
func splitCC(name string) (base string, n int, kind ccKind, ok bool) {
	i := len(name)
	for i > 0 && name[i-1] >= '0' && name[i-1] <= '9' {
		i--
	}
	if i == len(name) || i == 0 || len(name)-i > 4 {
		return "", 0, 0, false
	}
	n, _ = strconv.Atoi(name[i:])
	rest := name[:i]
	for _, s := range []struct {
		suffix string
		kind   ccKind
	}{{"_oncc", ccOn}, {"_curvecc", ccCurve}, {"_smoothcc", ccSmooth}, {"_stepcc", ccStep}, {"_cc", ccOn}, {"cc", ccOn}} {
		if strings.HasSuffix(rest, s.suffix) {
			base = strings.TrimSuffix(rest, s.suffix)
			if base == "" || base == "lo" || base == "hi" {
				return "", 0, 0, false
			}
			return base, n, s.kind, true
		}
	}
	return "", 0, 0, false
}

// ccSource maps a controller number of SFZ, with the extended numbers of
// ARIA, to a modulator source.
func ccSource(n int) (src synth.ModSource, cc uint8, ok bool) {
	switch {
	case n >= 0 && n <= 127:
		return synth.ModSourceCC, uint8(n), true
	case n == 128:
		return synth.ModSourcePitchWheel, 0, true
	case n == 129:
		return synth.ModSourceChannelPressure, 0, true
	case n == 130:
		return synth.ModSourcePolyPressure, 0, true
	case n == 131:
		return synth.ModSourceVelocity, 0, true
	case n == 133:
		return synth.ModSourceKey, 0, true
	case n == 135:
		return synth.ModSourceRandom, 0, true
	case n == 136:
		return synth.ModSourceRandomBipolar, 0, true
	case n == 137:
		return synth.ModSourceAlternate, 0, true
	case n == 140:
		return synth.ModSourceKeyDelta, 0, true
	case n == 141:
		return synth.ModSourceKeyDeltaAbs, 0, true
	}
	// 132 (note off velocity) and 134 (note gate) have no source: the
	// engine does not receive the release velocity, and the gate changes
	// with other notes.
	return 0, 0, false
}

// rawSource reports whether the source is in semitones, not normalized to
// 0 to 1, so that tables and curves over 0 to 127 do not apply to it.
func rawSource(s synth.ModSource) bool {
	return s == synth.ModSourceKeyDelta || s == synth.ModSourceKeyDeltaAbs
}

// ccRef is one controller opcode of a base opcode, such as cutoff_oncc74.
type ccRef struct {
	name  string
	n     int
	value float64
	curve *curve // nil is linear.
	src   synth.ModSource
	cc    uint8
}

// input is the modulator input of a controller whose value is used as is.
func (ref ccRef) input() synth.ModInput {
	in := synth.ModInput{Source: ref.src, CC: ref.cc}
	if ref.src == synth.ModSourcePitchWheel && ref.curve == nil {
		in.Bipolar = true
	}
	if ref.curve != nil {
		in.Table, in.Bipolar = ref.curve.table()
	}
	return in
}

// shape is the unit input at 7 bit input i: the curve, or linear (bipolar
// for the pitch wheel).
func (ref ccRef) shape(i int) float64 {
	switch {
	case ref.curve != nil:
		return ref.curve.v[i]
	case ref.src == synth.ModSourcePitchWheel:
		return 2*linShape(i) - 1
	}
	return linShape(i)
}

// ccRefs reads the controller opcodes of base and marks them, with their
// _curvecc, _smoothcc and _stepcc, as used. One whose controller has no
// source stays unread and is reported.
func (p *parser) ccRefs(c *conv, base string) []ccRef {
	var refs []ccRef
	for _, name := range c.names() {
		b, n, kind, ok := splitCC(name)
		if !ok || kind != ccOn || b != base {
			continue
		}
		src, cc, ok := ccSource(n)
		if !ok {
			continue
		}
		ref := ccRef{name: name, n: n, value: c.num(name, 0), src: src, cc: cc}
		if cn := fmt.Sprintf("%s_curvecc%d", base, n); c.has(cn) && !rawSource(src) {
			idx := c.num(cn, 0)
			if cv, ok := p.curveFor(int(idx)); ok {
				ref.curve = cv
			} else {
				bump(&p.l.info.Unsupported, cn)
			}
		}
		for _, k := range []string{"smooth", "step"} {
			if kn := fmt.Sprintf("%s_%scc%d", base, k, n); c.has(kn) {
				c.used[kn] = true
				bump(&p.l.info.Approximated, kn)
			}
		}
		refs = append(refs, ref)
	}
	return refs
}

// ccRefsNorm is ccRefs without the sources that are not normalized, for
// the opcodes that map the controller through a table over 0 to 127. Those
// opcodes stay unread and are reported.
func (p *parser) ccRefsNorm(c *conv, base string) []ccRef {
	refs := p.ccRefs(c, base)
	out := refs[:0]
	for _, ref := range refs {
		if rawSource(ref.src) {
			c.used[ref.name] = false
			continue
		}
		out = append(out, ref)
	}
	return out
}

// hasCC reports whether a controller opcode of base that can be read is set.
func (c *conv) hasCC(base string) bool {
	for _, name := range c.names() {
		b, n, kind, ok := splitCC(name)
		if !ok || kind != ccOn || b != base {
			continue
		}
		if _, _, ok := ccSource(n); ok {
			return true
		}
	}
	return false
}

// useAllExceptCC marks the opcodes with the prefix as used, but not the
// controller ones, which are reported unless something reads them.
func (c *conv) useAllExceptCC(prefix string) {
	for _, m := range c.ops {
		for k := range m {
			if !strings.HasPrefix(k, prefix) {
				continue
			}
			if _, _, _, ok := splitCC(k); !ok {
				c.used[k] = true
			}
		}
	}
}

// linearCC is an opcode whose controller form adds scale times the
// opcode's value, in the unit of the destination, to the destination.
type linearCC struct {
	base   string
	dest   synth.ModDest
	scale  float64
	filter bool // needs an active filter.
}

var linearCCs = []linearCC{
	{"volume", synth.ModDestAttenuation, -1, false},
	{"gain", synth.ModDestAttenuation, -1, false}, // SFZ v1 name of volume_onccN.
	{"pan", synth.ModDestPan, 0.01, false},
	{"tune", synth.ModDestPitch, 1, false},
	{"pitch", synth.ModDestPitch, 1, false},
	{"cutoff", synth.ModDestFilterCutoff, 1, true},
	{"resonance", synth.ModDestFilterQ, 1, true},
	{"pitchlfo_depth", synth.ModDestVibLFOToPitch, 1, false},
	{"fillfo_depth", synth.ModDestModLFOToFilter, 1, false},
	{"amplfo_depth", synth.ModDestModLFOToVolume, 1, false},
	{"pitcheg_depth", synth.ModDestModEnvToPitch, 1, false},
	{"fileg_depth", synth.ModDestModEnvToFilter, 1, false},
	{"offset", synth.ModDestSampleStart, 1, false},
}

// ccModulators adds the modulators of the controller opcodes that map
// linearly, and amplitude, whose gain is not linear in dB.
func (p *parser) ccModulators(c *conv, r *synth.Region, filter bool) {
	for _, lc := range linearCCs {
		for _, ref := range p.ccRefs(c, lc.base) {
			if lc.filter && !filter {
				// SFZ has no filter without a cutoff: leave the opcode
				// unread, so that it is reported.
				c.used[ref.name] = false
				continue
			}
			if ref.value == 0 {
				continue
			}
			p.add(r, synth.Modulator{Source: ref.input(), Dest: lc.dest, Amount: ref.value * lc.scale})
		}
	}
	// amplitude_onccN multiplies the gain by value percent times the
	// controller, so a controller at 0 silences the region: sforzando 1.982
	// plays amplitude_oncc1=-50 at CC 0, 127 and 64 silent, at -6.02 and at
	// -11.97 dB (tag C: matches the sforzando render; sfizz 1.2.3 the
	// same). The sign only inverts the polarity, which the engine does not
	// play.
	for _, ref := range p.ccRefsNorm(c, "amplitude") {
		s, ok := shapedTable(func(i int) float64 {
			// 144 dB, the most the engine attenuates, for a gain of 0.
			g := math.Abs(ref.value*ref.shape(i)) / 100
			if g <= 0 {
				return 144
			}
			return math.Min(-20*math.Log10(g), 144)
		})
		if !ok {
			continue
		}
		p.add(r, synth.Modulator{
			Source: synth.ModInput{Source: ref.src, CC: ref.cc, Table: s.table, Bipolar: s.bipolar},
			Dest:   synth.ModDestAttenuation, Amount: s.amount,
		})
	}
}

// gainProduct adds the modulators of an amplitude opcode name (percent)
// that multiplies the gain by its value times f of the source src (f of
// -1 to 1, at least 0), as egN_amplitude and lfoN_amplitude do. Its
// controller forms add percent to the value, as SFZ _onccN forms do: the
// gain is (a + c*x)/100 times f, a product, so the source and the
// controller are separate modulators of the attenuation. With more than
// one controller form, the ones after the first are tables relative to the
// base value, counted as approximated, or reported as unsupported for a
// base of 0. It reports whether it added a modulator.
func (p *parser) gainProduct(c *conv, r *synth.Region, name string, src synth.ModInput, f func(float64) float64) bool {
	a := 0.0
	if c.has(name) {
		a = clamp(c.num(name, 0), -1e5, 1e5)
	}
	var refs []ccRef
	for _, ref := range p.ccRefs(c, name) {
		if ref.value != 0 {
			refs = append(refs, ref)
		}
	}
	if a == 0 && len(refs) == 0 {
		return false
	}
	// atten is the attenuation of a gain of g percent, 144 dB, the most the
	// engine attenuates, for 0.
	atten := func(g float64) float64 {
		if g = math.Abs(g); g <= 0 {
			return 144
		}
		return math.Min(-20*math.Log10(g/100), 144)
	}
	scale := a
	if len(refs) > 0 {
		scale = 100
	}
	added := false
	var d [tableLen]float64
	m := 0.0
	for i := range d {
		d[i] = atten(scale * f(2*float64(i)/(tableLen-1)-1))
		m = math.Max(m, math.Abs(d[i]))
	}
	if m > 1e-9 {
		in := src
		in.Table = make([]float32, tableLen)
		for i, x := range d {
			in.Table[i] = float32((x/m + 1) / 2)
		}
		p.add(r, synth.Modulator{Source: in, Dest: synth.ModDestAttenuation, Amount: m})
		added = true
	}
	for k, ref := range refs {
		rel := 0.0
		if k > 0 {
			if a == 0 {
				c.used[ref.name] = false // reported as unsupported.
				continue
			}
			rel = atten(a)
			bump(&p.l.info.Approximated, ref.name)
		}
		s, ok := shapedTable(func(i int) float64 { return atten(a+ref.value*ref.shape(i)) - rel })
		if !ok {
			continue
		}
		p.add(r, synth.Modulator{
			Source: synth.ModInput{Source: ref.src, CC: ref.cc, Table: s.table, Bipolar: s.bipolar},
			Dest:   synth.ModDestAttenuation, Amount: s.amount,
		})
		added = true
	}
	return added
}

// gainDB is the attenuation of an amplitude in percent, at most silenceDB.
func gainDB(percent float64) float64 {
	if percent <= 0 {
		return silenceDB
	}
	return math.Min(-20*math.Log10(percent/100), silenceDB)
}

// timecents is the SoundFont timecent value of a time in seconds, with a
// floor of one millisecond.
func timecents(sec float64) float64 {
	return 1200 * math.Log2(math.Max(clamp(sec, 0, 100), 1.0/1024))
}

// egDests are the note on destinations of an envelope.
type egDests struct{ delay, attack, hold, decay, sustain, release synth.ModDest }

var (
	ampDests = egDests{
		synth.ModDestVolDelay, synth.ModDestVolAttack, synth.ModDestVolHold,
		synth.ModDestVolDecay, synth.ModDestVolSustain, synth.ModDestVolRelease,
	}
	modDests = egDests{
		synth.ModDestModDelay, synth.ModDestModAttack, synth.ModDestModHold,
		synth.ModDestModDecay, synth.ModDestModSustain, synth.ModDestModRelease,
	}
)

// egModulators adds the modulators of the envelope with the prefix whose
// base values are base: the _vel2 opcodes, from the velocity, and the
// controller opcodes. The envelope times change in timecents and the
// sustain in dB or as a fraction, each evaluated against the base value, so
// a time or sustain moved by several sources combines their changes in the
// engine's unit, which only approximates SFZ's sum of seconds or percent.
func (p *parser) egModulators(c *conv, r *synth.Region, prefix string, base egParams, d egDests, ampSustain bool) {
	type param struct {
		name string
		dest synth.ModDest
		base float64
		f    func(x float64) float64
		time *float64 // the envelope time in the region, nil for the sustain.
	}
	timeF := func(b float64) func(float64) float64 {
		return func(x float64) float64 { return timecents(b + x) }
	}
	sustain := func(x float64) float64 { return clamp((base.sustain+x)/100, 0, 1) }
	if ampSustain {
		sustain = func(x float64) float64 { return gainDB(base.sustain + x) }
	}
	env := &r.ModulationEnvelope
	if ampSustain {
		env = &r.VolumeEnvelope
	}
	params := []param{
		{"delay", d.delay, base.delay, timeF(base.delay), &env.Delay},
		{"attack", d.attack, base.attack, timeF(base.attack), &env.Attack},
		{"hold", d.hold, base.hold, timeF(base.hold), &env.Hold},
		{"decay", d.decay, base.decay, timeF(base.decay), &env.Decay},
		{"sustain", d.sustain, base.sustain, sustain, nil},
		{"release", d.release, base.release, timeF(base.release), &env.Release},
	}
	for _, pa := range params {
		added := false
		if c.has(prefix + "vel2" + pa.name) {
			v := c.num(prefix+"vel2"+pa.name, 0)
			added = p.quant(r, pa.dest, synth.ModSourceVelocity, 0, linShape, v, pa.f) || added
		}
		for _, ref := range p.ccRefsNorm(c, prefix+pa.name) {
			added = p.quant(r, pa.dest, ref.src, ref.cc, ref.shape, ref.value, pa.f) || added
		}
		// The engine scales a time by the timecents of its modulators, so a
		// time of 0 would stay 0. timecents measures from its floor of
		// 1/1024 s, so with that as the base a single modulator adds its
		// seconds exactly, as sforzando 1.982, sfizz and liquidsfz do from 0
		// (tag W: ampeg_attack=0 ampeg_vel2attack=1 reaches -1.5 dB at 0.84
		// s at velocity 127 and 0.43 s at 64, a linear attack of 1 s and 0.5
		// s; ampeg_attack_oncc1=1 likewise).
		if added && pa.time != nil && *pa.time < 1.0/1024 {
			*pa.time = 1.0 / 1024
		}
	}
}

// hasEGShape reports whether an opcode that shapes the envelope with the
// prefix, other than its depth, is set.
func (c *conv) hasEGShape(prefix string) bool {
	for _, m := range c.ops {
		for k := range m {
			rest, ok := strings.CutPrefix(k, prefix)
			if !ok {
				continue
			}
			rest = strings.TrimPrefix(rest, "vel2")
			for _, n := range []string{"delay", "attack", "hold", "decay", "sustain", "release"} {
				if strings.HasPrefix(rest, n) {
					return true
				}
			}
		}
	}
	return false
}

// velocity adds the modulators of the velocity opcodes: amp_veltrack and
// amp_velcurve_N, fil_veltrack and pitch_veltrack.
//
// The gain of a note at velocity v is
//
//	(1-t) + t g(v)    for t = amp_veltrack/100 >= 0
//	|t| (1 - g(v))    for t < 0
//
// The negative form is sforzando 1.982's (tag W: sfizz 1.2.3 and liquidsfz
// renders agree): amp_veltrack=-100
// plays velocity 127 silent and 96, 64 and 32 at -7.36, -2.55 and -0.57
// dB, and -50 plays them silent and at -13.4, -8.6 and -6.6 dB re the
// plain region.
//
// where g is the curve through the amp_velcurve_N points, linear between
// them, with (0, 0) and (127, 1) where not given, and (v/127)^2 without any
// points. The modulator adds the attenuation -20 log10(gain) dB, at most
// 100: its table holds that attenuation divided by the largest one, and its
// amount is the largest one. The engine's own velocity curve, 40 log10(127/v)
// dB, is exactly the default (t = 1, no points), so then it stays on and no
// modulator is added. A flat curve (t = 0) turns the default off and adds
// nothing.
func (p *parser) velocity(c *conv, r *synth.Region, filter bool) {
	t := clamp(c.num("amp_veltrack", 100), -100, 100) / 100
	pts := map[int]float64{}
	for _, name := range c.names() {
		rest, ok := strings.CutPrefix(name, "amp_velcurve_")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(rest)
		if err != nil || n < 0 || n >= tableLen {
			continue
		}
		pts[n] = clamp(c.num(name, 0), 0, 1)
	}
	if t != 1 || len(pts) > 0 {
		r.NoDefaultVelocity = true
		var g func(v int) float64
		if len(pts) == 0 {
			g = func(v int) float64 { return linShape(v) * linShape(v) }
		} else {
			if _, ok := pts[0]; !ok {
				pts[0] = 0
			}
			if _, ok := pts[tableLen-1]; !ok {
				pts[tableLen-1] = 1
			}
			cv := fromPoints(pts)
			g = func(v int) float64 { return cv.v[v] }
		}
		if s, ok := shapedTable(func(v int) float64 {
			if t < 0 {
				return gainDB(-100 * t * (1 - g(v)))
			}
			return gainDB(100 * ((1 - t) + t*g(v)))
		}); ok {
			p.add(r, synth.Modulator{
				Source: synth.ModInput{Source: synth.ModSourceVelocity, Table: s.table},
				Dest:   synth.ModDestAttenuation, Amount: s.amount,
			})
		}
	}

	if pv := c.num("pitch_veltrack", 0); pv != 0 {
		p.add(r, synth.Modulator{Source: velInput, Dest: synth.ModDestPitch, Amount: clamp(pv, -1e5, 1e5)})
	}
	fv := c.num("fil_veltrack", 0)
	if filter {
		if fv != 0 {
			p.add(r, synth.Modulator{Source: velInput, Dest: synth.ModDestFilterCutoff, Amount: clamp(fv, -1e5, 1e5)})
		}
	} else if fv != 0 {
		c.used["fil_veltrack"] = false // reported.
	}
}

// keytrack adds amp_keytrack, dB of gain per key from amp_keycenter, and
// fil_keytrack, cents of cutoff per key from fil_keycenter. The change is
// signed around the center, so the table is bipolar. A boost beyond the
// 0 dB of the region's attenuation is clamped by the engine and counted as
// an approximation.
func (p *parser) keytrack(c *conv, r *synth.Region, filter bool) {
	key := synth.ModInput{Source: synth.ModSourceKey}
	if kt := clamp(c.num("amp_keytrack", 0), -96, 12); kt != 0 {
		center := float64(c.note("amp_keycenter", 60))
		d := func(k int) float64 { return -kt * (float64(k) - center) }
		if s, ok := shapedTable(d); ok {
			key.Table, key.Bipolar = s.table, s.bipolar
			p.add(r, synth.Modulator{Source: key, Dest: synth.ModDestAttenuation, Amount: s.amount})
		}
	}
	c.num("amp_keycenter", 60)
	if kt := c.num("fil_keytrack", 0); kt != 0 {
		center := float64(c.note("fil_keycenter", 60))
		switch s, ok := shapedTable(func(k int) float64 { return kt * (float64(k) - center) }); {
		case !filter:
			c.used["fil_keytrack"] = false // reported.
		case ok:
			p.add(r, synth.Modulator{
				Source: synth.ModInput{Source: synth.ModSourceKey, Table: s.table, Bipolar: s.bipolar},
				Dest:   synth.ModDestFilterCutoff, Amount: s.amount,
			})
		}
	}
	c.num("fil_keycenter", 60)
}

// bend adds the pitch wheel range of bend_up and bend_down, cents at the top
// and bottom of the wheel, beyond the engine's own bend. The engine bends by
// its RPN range, 200 cents by default, which SFZ's default matches, so only
// the difference is added. It is exact while the channel's RPN range stays
// at the default.
func (p *parser) bend(c *conv, r *synth.Region) {
	up := clamp(c.num("bend_up", 200), -12000, 12000)
	down := clamp(c.num("bend_down", -200), -12000, 12000)
	if up == 200 && down == -200 {
		return
	}
	d := func(i int) float64 {
		// The wheel position at the top 7 bits, -1 to 1 with 64 centered.
		if i >= 64 {
			return (up - 200) * float64(i-64) / 63
		}
		return (-down - 200) * float64(i-64) / 64
	}
	if s, ok := shapedTable(d); ok {
		p.add(r, synth.Modulator{
			Source: synth.ModInput{Source: synth.ModSourcePitchWheel, Table: s.table, Bipolar: s.bipolar},
			Dest:   synth.ModDestPitch, Amount: s.amount,
		})
	}
}

// selection reads the conditions under which the region plays.
func (p *parser) selection(c *conv) synth.Selection {
	info := &p.l.info
	var s synth.Selection
	trig, _ := c.get("trigger")
	switch t := strings.ToLower(strings.TrimSpace(trig)); t {
	case "", "attack":
	case "release":
		s.Trigger = synth.TriggerRelease
	case "release_key":
		// "Region will play on note-off. Ignores sustain pedal."
		// (sfzformat.com trigger, tag S); sforzando 1.982 and sfizz renders
		// start it at the key's note off with the pedal down.
		s.Trigger = synth.TriggerReleaseKey
	case "first":
		s.Trigger = synth.TriggerFirst
	case "legato":
		s.Trigger = synth.TriggerLegato
	default:
		bump(&info.Unsupported, "trigger="+t)
	}
	if c.has("seq_length") || c.has("seq_position") {
		s.SeqLength = int(clamp(c.num("seq_length", 1), 1, 1<<20))
		s.SeqPosition = int(clamp(c.num("seq_position", 1), 1, 1<<20))
	}
	if c.has("lorand") || c.has("hirand") {
		s.RandLo = clamp(c.num("lorand", 0), 0, 1)
		s.RandHi = clamp(c.num("hirand", 1), 0, 1)
	}

	opt := func(name string) synth.OptKey {
		if !c.has(name) {
			return synth.OptKey{}
		}
		k := c.note(name, -1)
		if k < 0 || k > 127 {
			return synth.OptKey{}
		}
		return synth.OptKey{Key: uint8(k), Set: true}
	}
	if c.has("sw_lokey") || c.has("sw_hikey") {
		lo, hi := c.note("sw_lokey", 0), c.note("sw_hikey", 127)
		s.SwitchSet = true
		s.SwitchLo, s.SwitchHi = uint8(clamp(float64(lo), 0, 127)), uint8(clamp(float64(hi), 0, 127))
		s.SwitchLast, s.SwitchDefault = opt("sw_last"), opt("sw_default")
	} else {
		// sw_last and sw_default only mean something in a key switch range.
		for _, n := range []string{"sw_last", "sw_default"} {
			if c.has(n) {
				bump(&info.Unsupported, n+" without sw_lokey")
			}
		}
	}
	s.SwitchDown, s.SwitchUp, s.SwitchPrevious = opt("sw_down"), opt("sw_up"), opt("sw_previous")

	seen := map[int]bool{}
	for _, name := range c.names() {
		for _, pre := range []string{"locc", "hicc"} {
			rest, ok := strings.CutPrefix(name, pre)
			if !ok {
				continue
			}
			n, err := strconv.Atoi(rest)
			if err != nil || n < 0 || n > 127 || seen[n] || strconv.Itoa(n) != rest {
				continue
			}
			seen[n] = true
			lo := clamp(c.num("locc"+rest, 0), 0, 127)
			hi := clamp(c.num("hicc"+rest, 127), 0, 127)
			s.CC = append(s.CC, synth.CCRange{CC: uint8(n), Lo: uint8(lo), Hi: uint8(hi)})
		}
	}
	sort.Slice(s.CC, func(i, j int) bool { return s.CC[i].CC < s.CC[j].CC })
	s.ReleaseDecay = clamp(c.num("rt_decay", 0), 0, 1000)
	return s
}
