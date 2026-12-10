package sfz

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// filterTypes are the fil_type and fil2_type values and the filter that
// plays them, with stages copies in series (0 for one). exact is false for
// a value that the engine only approximates with the filter of the same
// family.
var filterTypes = map[string]struct {
	typ    synth.FilterType
	exact  bool
	stages uint8
}{
	"lpf_2p": {synth.FilterLowpass, true, 0}, "hpf_2p": {synth.FilterHighpass, true, 0},
	"bpf_2p": {synth.FilterBandpass, true, 0}, "brf_2p": {synth.FilterNotch, true, 0},
	"lpf_1p": {synth.FilterLowpass1, true, 0}, "hpf_1p": {synth.FilterHighpass1, true, 0},
	// The state variable filters have the responses of the biquads.
	"lpf_2p_sv": {synth.FilterLowpass, false, 0}, "hpf_2p_sv": {synth.FilterHighpass, false, 0},
	"bpf_2p_sv": {synth.FilterBandpass, false, 0}, "brf_2p_sv": {synth.FilterNotch, false, 0},
	// No one pole bandpass or reject: the two pole filter of the same
	// family.
	"bpf_1p": {synth.FilterBandpass, false, 0}, "brf_1p": {synth.FilterNotch, false, 0},
	// sforzando 1.982 renders lpf_4p and hpf_4p at cutoff 1000 with twice
	// the dB of lpf_2p and hpf_2p at every frequency (0.64/-21.72/-48.25
	// against 0.32/-10.90/-24.16 dB at 1k/2k/4k): the two pole filter
	// twice in series. The six pole ones, not measured, run it three
	// times.
	"lpf_4p": {synth.FilterLowpass, true, 2}, "lpf_6p": {synth.FilterLowpass, false, 3},
	"hpf_4p": {synth.FilterHighpass, true, 2}, "hpf_6p": {synth.FilterHighpass, false, 3},
}

// filterType maps the value of the opcode (fil_type or fil2_type) to an
// engine filter and its number of stages. A value the engine cannot play
// is counted as unsupported and reports false, and the filter is left off;
// an approximated one is counted as such.
func (p *parser) filterType(opcode, value string) (synth.FilterType, uint8, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return synth.FilterLowpass, 0, true
	}
	ft, ok := filterTypes[value]
	switch {
	case !ok:
		bump(&p.l.info.Unsupported, opcode+"="+value)
		return synth.FilterLowpass, 0, false
	case !ft.exact:
		bump(&p.l.info.Approximated, opcode+"="+value)
	}
	return ft.typ, ft.stages, true
}

// filter2 reads the second filter, which runs after the first: fil2_type,
// cutoff2 (Hz) and resonance2 (dB) into [synth.Region.Filter2], and its
// modulators: fil2_veltrack and fil2_keytrack (cents of cutoff, as for the
// first filter, with fil2_keycenter) and the controller forms cutoff2_onccX
// (cents) and resonance2_onccX (dB). Like the first filter it exists only
// with a cutoff below 20 kHz; its modulators are not read without it.
func (p *parser) filter2(c *conv, r *synth.Region) {
	typ, _ := c.get("fil2_type")
	ft, stages, ok := p.filterType("fil2_type", typ)
	cutoff := c.num("cutoff2", 0)
	q := c.num("resonance2", 0)
	if !ok || cutoff <= 0 || cutoff >= 20000 {
		return
	}
	r.Filter2 = synth.RegionFilter{Type: ft, Cutoff: cutoff, Q: clamp(q, 0, 96), Stages: stages}

	if v := clamp(c.num("fil2_veltrack", 0), -1e5, 1e5); v != 0 {
		p.add(r, synth.Modulator{Source: velInput, Dest: synth.ModDestFilter2Cutoff, Amount: v})
	}
	if kt := c.num("fil2_keytrack", 0); kt != 0 {
		center := float64(c.note("fil2_keycenter", 60))
		if s, ok := shapedTable(func(k int) float64 { return kt * (float64(k) - center) }); ok {
			p.add(r, synth.Modulator{
				Source: synth.ModInput{Source: synth.ModSourceKey, Table: s.table, Bipolar: s.bipolar},
				Dest:   synth.ModDestFilter2Cutoff, Amount: s.amount,
			})
		}
	}
	c.num("fil2_keycenter", 60)
	for _, d := range []struct {
		base string
		dest synth.ModDest
	}{{"cutoff2", synth.ModDestFilter2Cutoff}, {"resonance2", synth.ModDestFilter2Q}} {
		for _, ref := range p.ccRefs(c, d.base) {
			if ref.value != 0 {
				p.add(r, synth.Modulator{Source: ref.input(), Dest: d.dest, Amount: ref.value})
			}
		}
	}
}

var varRE = regexp.MustCompile(`^var(\d+)_(.+)$`)

// varTargets are the destinations of a varNN_<target> opcode: the variable
// times the opcode value, times scale, is added to dest. need says which
// filter has to exist: 1 the first, 2 the second.
var varTargets = []struct {
	name  string
	dest  synth.ModDest
	scale float64
	need  int
}{
	{"pitch", synth.ModDestPitch, 1, 0},
	{"tune", synth.ModDestPitch, 1, 0},
	{"volume", synth.ModDestAttenuation, -1, 0},
	{"pan", synth.ModDestPan, 0.01, 0},
	{"cutoff", synth.ModDestFilterCutoff, 1, 1},
	{"resonance", synth.ModDestFilterQ, 1, 1},
	{"cutoff2", synth.ModDestFilter2Cutoff, 1, 2},
	{"resonance2", synth.ModDestFilter2Q, 1, 2},
}

// ariaVars reads the ARIA variables varNN.
//
// A variable is a value built from controllers: each varNN_onccX is a
// controller (with varNN_curveccX as its curve) times the opcode value, and
// varNN_mod says how the controllers combine: add, the default, sums them,
// mult multiplies them, so a controller at 0 silences the variable. A
// varNN_<target> adds the variable times its value to the target, in the
// target's own unit as the lfoN_<target> opcodes do: pitch and tune (cents),
// volume (dB), pan (percent), cutoff (cents), resonance (dB), cutoff2 and
// resonance2.
//
// The mapping onto Modulators:
//   - add: one Modulator per controller, with the controller as Source and
//     the opcode value times the target value as Amount.
//   - mult of one controller: the same single Modulator.
//   - mult of two controllers: one Modulator with the first controller (by
//     controller number) as Source and the second as AmountSource, since the
//     Modulator output is Amount times both inputs. The values of the
//     controllers multiply into Amount.
//   - mult of more than two: a Modulator takes two inputs, so the third and
//     later controllers are dropped, which is counted as approximated
//     (varNN_mod=mult>2). They still multiply into Amount.
//
// The SFZ page does not say how a variable combines with several targets
// or with the region's own target value, nor the default of varNN_mod
// beyond that add is the default of modulation destinations; the target
// is taken as base plus variable times value. The amplitude, and other
// targets than the ones above, are not read.
func (p *parser) ariaVars(c *conv, r *synth.Region) {
	targets := map[int][]string{} // variable number to its target opcodes.
	nums := map[int]string{}      // and its prefix as written.
	for _, name := range c.names() {
		m := varRE.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n > 1<<20 {
			continue
		}
		pre := "var" + m[1]
		nums[n] = pre
		for _, t := range varTargets {
			if m[2] == t.name {
				targets[n] = append(targets[n], t.name)
			}
		}
	}
	keys := make([]int, 0, len(nums))
	for n := range nums {
		keys = append(keys, n)
	}
	sort.Ints(keys)
	for _, n := range keys {
		pre := nums[n]
		mode := "add"
		if s, ok := c.get(pre + "_mod"); ok {
			switch s = strings.ToLower(strings.TrimSpace(s)); s {
			case "add", "mult":
				mode = s
			default:
				bump(&p.l.info.Invalid, pre+"_mod")
			}
		}
		refs := p.ccRefs(c, pre)
		sort.SliceStable(refs, func(i, j int) bool { return refs[i].n < refs[j].n })
		for _, t := range varTargets {
			if !c.has(pre + "_" + t.name) {
				continue
			}
			if (t.need == 1 && r.FilterCutoff <= 0) || (t.need == 2 && r.Filter2.Cutoff <= 0) {
				continue // not read: reported.
			}
			amount := clamp(c.num(pre+"_"+t.name, 0), -1e5, 1e5) * t.scale
			if amount == 0 {
				continue
			}
			p.varModulators(r, refs, mode, t.dest, amount)
		}
	}
}

// varModulators adds the modulators of one target of a variable with the
// controllers refs, combined as mode.
func (p *parser) varModulators(r *synth.Region, refs []ccRef, mode string, dest synth.ModDest, amount float64) {
	if mode == "add" || len(refs) == 1 {
		for _, ref := range refs {
			if ref.value != 0 {
				p.add(r, synth.Modulator{Source: ref.input(), Dest: dest, Amount: amount * ref.value})
			}
		}
		return
	}
	if len(refs) == 0 {
		return
	}
	prod := 1.0
	for _, ref := range refs {
		prod *= ref.value
	}
	if len(refs) > 2 {
		bump(&p.l.info.Approximated, "varNN_mod=mult>2")
	}
	if prod == 0 || math.IsNaN(prod) {
		return
	}
	p.add(r, synth.Modulator{Source: refs[0].input(), AmountSource: refs[1].input(), Dest: dest, Amount: amount * prod})
}

// hasFilter reports whether the filter a destination needs exists: the
// second one when second is set, else the first, whose existence the
// caller passes as first.
func hasFilter(r *synth.Region, first, second bool) bool {
	if second {
		return r.Filter2.Cutoff > 0
	}
	return first
}
