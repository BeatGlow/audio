package sfz

import (
	"sort"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// maxEQ is the number of equalizer bands one region keeps; the engine plays
// that many. The SFZ specification defines three.
const maxEQ = 8

// eqDefaultFreq are the SFZ defaults of eq1_freq, eq2_freq and eq3_freq in
// Hz. Further bands start at the last one.
var eqDefaultFreq = [...]float64{50, 500, 5000}

// eqKinds are the band parameters, in the order of the destinations from
// [synth.ModDestEQFrequency].
var eqKinds = [...]string{"freq", "bw", "gain"}

// eqIndex ensures that r has the band with the number n, and returns its
// index, or -1 when n is out of range. A band that is added starts with the
// SFZ defaults and a gain of 0.
func eqIndex(r *synth.Region, n int) int {
	if n < 1 || n > maxEQ {
		return -1
	}
	for len(r.EQ) < n {
		k := len(r.EQ)
		r.EQ = append(r.EQ, synth.RegionEQ{Frequency: eqDefaultFreq[min(k, len(eqDefaultFreq)-1)], Bandwidth: 1})
	}
	return n - 1
}

// eqBandNumbers lists, in order, the numbers N of the opcodes that start
// with pre+"eq": eqN_ followed by a parameter (pre is "") or, for a
// generator prefix such as "lfo1_", eqNfreq, eqNbw or eqNgain.
func (c *conv) eqBandNumbers(pre string) []int {
	seen := map[int]bool{}
	for _, name := range c.names() {
		rest, ok := strings.CutPrefix(name, pre+"eq")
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
		tail := rest[i:]
		match := strings.HasPrefix(tail, "_")
		if pre != "" {
			match = false
			for _, k := range eqKinds {
				match = match || strings.HasPrefix(tail, k)
			}
		}
		if match {
			n, _ := strconv.Atoi(rest[:i])
			seen[n] = true
		}
	}
	out := make([]int, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

// ariaEQ reads the equalizer bands eqN into [synth.Region.EQ]. Band N is
// index N-1, N from 1 to maxEQ. eqN_freq (Hz), eqN_bw (octaves) and
// eqN_gain (dB) set it, clamped to the SFZ ranges, with the defaults of the
// specification. eqN_vel2freq (Hz) and eqN_vel2gain (dB) scale with the
// velocity; the _onccX forms of freq, bw and gain add Hz, octaves or dB times
// the controller. All of them are modulators of the band, summed by the
// engine. The other eqN opcodes, such as eqN_type, are reported.
func (p *parser) ariaEQ(c *conv, r *synth.Region) {
	for _, n := range c.eqBandNumbers("") {
		idx := eqIndex(r, n)
		if idx < 0 {
			continue // reported.
		}
		pre := "eq" + strconv.Itoa(n)
		b := r.EQ[idx]
		if c.has(pre + "_freq") {
			b.Frequency = clamp(c.num(pre+"_freq", b.Frequency), 0, 30000)
		}
		if c.has(pre + "_bw") {
			b.Bandwidth = clamp(c.num(pre+"_bw", 1), 0.001, 4)
		}
		if c.has(pre + "_gain") {
			b.Gain = clamp(c.num(pre+"_gain", 0), -96, 24)
		}
		r.EQ[idx] = b
		for k, kind := range eqKinds {
			dest := synth.ModDestEQFrequency + synth.ModDest(k)
			for _, ref := range p.ccRefs(c, pre+"_"+kind) {
				if ref.value != 0 {
					p.add(r, synth.Modulator{Source: ref.input(), Dest: dest, DestIndex: uint8(idx), Amount: ref.value})
				}
			}
		}
		for _, vel := range []struct {
			name string
			dest synth.ModDest
		}{{"_vel2freq", synth.ModDestEQFrequency}, {"_vel2gain", synth.ModDestEQGain}} {
			if c.has(pre + vel.name) {
				if v := clamp(c.num(pre+vel.name, 0), -30000, 30000); v != 0 {
					p.add(r, synth.Modulator{Source: velInput, Dest: vel.dest, DestIndex: uint8(idx), Amount: v})
				}
			}
		}
	}
}

// eqDepths adds the modulators of the equalizer destinations of a generator:
// pre is "lfoN_" or "egN_", and the opcodes are pre+"eqMfreq", "eqMbw" and
// "eqMgain" (a depth in Hz, octaves or dB) with their _onccX forms. src is
// the generator output. It reports whether it added a modulator.
func (p *parser) eqDepths(c *conv, r *synth.Region, pre string, src synth.ModInput) bool {
	added := false
	for _, n := range c.eqBandNumbers(pre) {
		idx := eqIndex(r, n)
		if idx < 0 {
			continue // reported.
		}
		for k, kind := range eqKinds {
			dest := synth.ModDestEQFrequency + synth.ModDest(k)
			name := pre + "eq" + strconv.Itoa(n) + kind
			if c.has(name) {
				if v := clamp(c.num(name, 0), -1e5, 1e5); v != 0 {
					p.add(r, synth.Modulator{Source: src, Dest: dest, DestIndex: uint8(idx), Amount: v})
					added = true
				}
			}
			for _, ref := range p.ccRefs(c, name) {
				if ref.value != 0 {
					p.add(r, synth.Modulator{Source: src, AmountSource: ref.input(), Dest: dest, DestIndex: uint8(idx), Amount: ref.value})
					added = true
				}
			}
		}
	}
	return added
}
