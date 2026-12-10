package sfz

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// maxLFOs is the number of ARIA lfoN generators one region keeps.
const maxLFOs = 16

// lfoWaves are the lfoN_wave values that the engine plays.
var lfoWaves = map[int]synth.LFOWave{
	0: synth.LFOTriangle, 1: synth.LFOSine, 2: synth.LFOPulse75, 3: synth.LFOSquare,
	4: synth.LFOPulse25, 5: synth.LFOPulse12, 6: synth.LFORampUp, 7: synth.LFORampDown,
	12: synth.LFOSampleHold,
}

// lfoDepth is a destination of an lfoN opcode: the LFO output times the
// opcode value, times scale, is added to dest.
type lfoDepth struct {
	name   string
	dest   synth.ModDest
	scale  float64
	filter bool // needs an active filter.
	second bool // needs the second filter, not the first.
}

var lfoDepths = []lfoDepth{
	{"pitch", synth.ModDestPitch, 1, false, false},
	{"volume", synth.ModDestAttenuation, -1, false, false},
	{"pan", synth.ModDestPan, 0.01, false, false},
	{"cutoff", synth.ModDestFilterCutoff, 1, true, false},
	{"resonance", synth.ModDestFilterQ, 1, true, false},
	{"cutoff2", synth.ModDestFilter2Cutoff, 1, true, true},
	{"resonance2", synth.ModDestFilter2Q, 1, true, true},
}

// lfoPrefix is one spelling, such as "lfo01_" or "lfo1_", of an LFO that
// some opcode of the region uses.
type lfoPrefix struct {
	prefix string
	n      int // the ARIA number, from 1.
}

// lfoPrefixes finds the lfoN_ prefixes of the opcodes set at any level.
func (c *conv) lfoPrefixes() []lfoPrefix {
	seen := map[string]bool{}
	var out []lfoPrefix
	for _, name := range c.names() {
		rest, ok := strings.CutPrefix(name, "lfo")
		if !ok {
			continue
		}
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 0 || i > 3 || i == len(rest) || rest[i] != '_' {
			continue
		}
		pre := name[:3+i+1]
		if seen[pre] {
			continue
		}
		seen[pre] = true
		n, _ := strconv.Atoi(rest[:i])
		out = append(out, lfoPrefix{pre, n})
	}
	return out
}

// lfoIndex ensures that r has the LFO with the ARIA number n and returns
// its index, or -1 when n is out of range.
func lfoIndex(r *synth.Region, n int) int {
	if n < 1 || n > maxLFOs {
		return -1
	}
	for len(r.LFOs) < n {
		r.LFOs = append(r.LFOs, synth.RegionLFO{})
	}
	return n - 1
}

// ariaLFOs reads the ARIA lfoN opcodes into Region.LFOs and modulators.
//
// An LFO n is Region.LFOs[n-1]: lfoN_wave, lfoN_freq, lfoN_delay,
// lfoN_fade and lfoN_phase set its generator. Its output goes to the
// destinations lfoN_pitch (cents), lfoN_volume (dB), lfoN_amplitude
// (percent), lfoN_pan (percent), lfoN_cutoff (cents) and lfoN_resonance (dB)
// as modulators with the LFO as source, and each destination's _onccX
// controller adds to its depth: the amount is the controller times the
// opcode value. lfoN_freq_onccX adds Hz to the frequency, and lfoN_freq_lfoM
// (and lfoN_freq_lfoM_onccX) adds Hz times the output of LFO M, so LFO M
// modulates the frequency of LFO N.
func (p *parser) ariaLFOs(c *conv, r *synth.Region, filter bool) {
	prefixes := c.lfoPrefixes()
	if len(prefixes) == 0 {
		return
	}
	for _, lp := range prefixes {
		idx := lfoIndex(r, lp.n)
		if idx < 0 {
			continue // reported as unsupported.
		}
		pre := lp.prefix
		l := r.LFOs[idx]
		if c.has(pre + "freq") {
			l.Frequency = clamp(c.num(pre+"freq", 0), 0, 1000)
		}
		if c.has(pre + "wave") {
			n := int(c.num(pre+"wave", 0))
			if w, ok := lfoWaves[n]; ok {
				l.Wave = w
			} else {
				c.used[pre+"wave"] = false // reported.
			}
		}
		if c.has(pre + "delay") {
			l.Delay = clamp(c.num(pre+"delay", 0), 0, 100)
		}
		if c.has(pre + "fade") {
			l.Fade = clamp(c.num(pre+"fade", 0), 0, 100)
		}
		if c.has(pre + "phase") {
			l.Phase = clamp(c.num(pre+"phase", 0), 0, 1)
		}
		r.LFOs[idx] = l

		src := synth.ModInput{Source: synth.ModSourceLFO, Index: uint8(idx)}
		p.lfoFreq(c, r, pre, idx)
		for _, d := range lfoDepths {
			name := pre + d.name
			if d.filter && !hasFilter(r, filter, d.second) {
				continue // reported.
			}
			if c.has(name) {
				if v := clamp(c.num(name, 0), -1e5, 1e5); v != 0 {
					p.add(r, synth.Modulator{Source: src, Dest: d.dest, Amount: v * d.scale})
				}
			}
			for _, ref := range p.ccRefs(c, name) {
				if ref.value != 0 {
					p.add(r, synth.Modulator{Source: src, AmountSource: ref.input(), Dest: d.dest, Amount: ref.value * d.scale})
				}
			}
		}
		p.lfoAmplitude(c, r, pre, src)
		p.eqDepths(c, r, pre, src)
		p.lfoNoteOn(c, r, pre, idx)
	}
}

// lfoFreq adds the modulators of the frequency of LFO idx: the controllers
// of lfoN_freq and the other LFOs of lfoN_freq_lfoM.
func (p *parser) lfoFreq(c *conv, r *synth.Region, pre string, idx int) {
	dest := func(src synth.ModInput, amount synth.ModInput, v float64) {
		if v != 0 {
			p.add(r, synth.Modulator{Source: src, AmountSource: amount, Dest: synth.ModDestLFOFrequency, DestIndex: uint8(idx), Amount: v})
		}
	}
	for _, ref := range p.ccRefs(c, pre+"freq") {
		dest(ref.input(), synth.ModInput{}, ref.value)
	}
	// The LFOs that modulate this one, from lfoN_freq_lfoM and its controller forms.
	base := pre + "freq_lfo"
	ms := map[int]string{}
	for _, name := range c.names() {
		rest, ok := strings.CutPrefix(name, base)
		if !ok {
			continue
		}
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 0 || i > 3 {
			continue
		}
		if m, _ := strconv.Atoi(rest[:i]); m >= 1 && m <= maxLFOs && (i == len(rest) || rest[i] == '_') {
			ms[m] = base + rest[:i]
		}
	}
	keys := make([]int, 0, len(ms))
	for m := range ms {
		keys = append(keys, m)
	}
	sort.Ints(keys)
	for _, m := range keys {
		name := ms[m]
		mi := lfoIndex(r, m)
		src := synth.ModInput{Source: synth.ModSourceLFO, Index: uint8(mi)}
		if c.has(name) {
			dest(src, synth.ModInput{}, clamp(c.num(name, 0), -1e5, 1e5))
		}
		for _, ref := range p.ccRefs(c, name) {
			dest(src, ref.input(), ref.value)
		}
	}
}

// lfoAmplitude adds lfoN_amplitude, a depth in percent that multiplies the
// gain by depth times the LFO: sforzando 1.982 plays lfo1_amplitude=50 on
// a sine at 1 Hz as 0.5 |sin|, -14.4, -9.0, -6.7 and -6.0 dB at 1/16 to
// 4/16 s, silent at the zero crossings and the same on the negative half
// (tag C: matches the sforzando render, and sfizz agrees). See gainProduct
// for the controller forms.
func (p *parser) lfoAmplitude(c *conv, r *synth.Region, pre string, src synth.ModInput) {
	p.gainProduct(c, r, pre+"amplitude", src, math.Abs)
}
