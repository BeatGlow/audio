package sfz

import (
	"math"
	"regexp"
	"sort"
	"strconv"

	"github.com/BeatGlow/audio/synth"
)

// maxEGPoints caps the points of one flexible envelope, and maxEnvelopes the
// envelopes of one region (the engine addresses them with a byte).
const (
	maxEGPoints  = 128
	maxEnvelopes = 255
)

var (
	egNameRE  = regexp.MustCompile(`^eg(\d+)_(.+)$`)
	egPointRE = regexp.MustCompile(`^(time|level|shape)(\d+)`)
)

// egDestOpcodes are the destinations of an ARIA flexible envelope with a
// linear depth: the opcode value, times scale, is added to dest.
var egDestOpcodes = []struct {
	name   string
	dest   synth.ModDest
	scale  float64
	filter bool // needs an active filter.
	second bool // needs the second filter, not the first.
}{
	{"pitch", synth.ModDestPitch, 1, false, false},
	{"cutoff", synth.ModDestFilterCutoff, 1, true, false},
	{"resonance", synth.ModDestFilterQ, 1, true, false},
	{"cutoff2", synth.ModDestFilter2Cutoff, 1, true, true},
	{"resonance2", synth.ModDestFilter2Q, 1, true, true},
	{"volume", synth.ModDestAttenuation, -1, false, false},
	{"pan", synth.ModDestPan, 0.01, false, false},
}

// egSpec is one egN of a region as read from its opcodes.
type egSpec struct {
	n      int
	pre    string // the opcode prefix as written, eg1 or eg01.
	points int    // the number of points: the highest index set, plus 1.
}

// flexEnvelopes reads the ARIA flexible envelopes egN of the region into
// [synth.Region.Envelopes] and adds the modulators of their destinations.
//
// The points are numbered from 0 as in SFZ: point 0 is reached after
// egN_time0 (normally 0) at egN_level0, so the envelope can start away from
// 0. Times and levels read as their base value; the controller forms of
// egN_timeX, egN_levelX and egN_shapeX change the envelope at note on, which
// the engine has no destination for, so they are reported. So are
// egN_dynamic, egN_loop and the other opcodes that are not read.
//
// An envelope with no destination and no egN_ampeg changes nothing and is
// not kept.
func (p *parser) flexEnvelopes(c *conv, r *synth.Region, filter bool) {
	specs := map[string]*egSpec{}
	for _, name := range c.names() {
		m := egNameRE.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n > 1<<20 {
			continue
		}
		s := specs[m[1]]
		if s == nil {
			s = &egSpec{n: n, pre: "eg" + m[1]}
			specs[m[1]] = s
		}
		if pm := egPointRE.FindStringSubmatch(m[2]); pm != nil {
			if i, err := strconv.Atoi(pm[2]); err == nil && i < 1<<20 {
				s.points = max(s.points, i+1)
			}
		}
	}
	if len(specs) == 0 {
		return
	}
	order := make([]*egSpec, 0, len(specs))
	for _, s := range specs {
		order = append(order, s)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].n != order[j].n {
			return order[i].n < order[j].n
		}
		return order[i].pre < order[j].pre
	})

	for _, s := range order {
		pre := s.pre
		if s.points > maxEGPoints {
			bump(&p.l.info.Unsupported, "eg_points>"+strconv.Itoa(maxEGPoints))
			continue
		}
		// Without egN_sustain the envelope sustains at point 0 and runs
		// from there at the note off (tag C: matches the sforzando render;
		// sforzando 1.982 holds eg1_pitch at 0 while the key is down and
		// plays the rise to point 1 after the note off, 247, 607 and 967
		// cents at 0.1, 0.25 and 0.4 s after it, and an eg1_ampeg envelope
		// is silent until the note off). sfizz 1.2.3 does the same.
		e := synth.RegionEnvelope{}
		if s.points > 0 {
			e.Points = make([]synth.EnvelopeSegment, s.points)
			for i := range e.Points {
				k := strconv.Itoa(i)
				e.Points[i] = synth.EnvelopeSegment{
					Time:  clamp(c.num(pre+"_time"+k, 0), 0, 100),
					Level: clamp(c.num(pre+"_level"+k, 0), -1, 1),
					Shape: clamp(c.num(pre+"_shape"+k, 0), -20, 20),
				}
			}
		}
		if c.has(pre + "_sustain") {
			e.Sustain = int(clamp(c.num(pre+"_sustain", -1), -1, maxEGPoints))
		}
		if c.has(pre + "_points") {
			c.num(pre+"_points", 0) // the point count follows from the opcodes set.
		}
		e.Amplitude = c.has(pre+"_ampeg") && c.num(pre+"_ampeg", 0) != 0 && len(e.Points) > 0
		if len(r.Envelopes) >= maxEnvelopes {
			bump(&p.l.info.Unsupported, "(envelope limit)")
			continue
		}
		idx := uint8(len(r.Envelopes))
		src := synth.ModInput{Source: synth.ModSourceEnvelope, Index: idx}
		used := e.Amplitude
		for _, d := range egDestOpcodes {
			name := pre + "_" + d.name
			if d.filter && !hasFilter(r, filter, d.second) {
				continue // not read: reported.
			}
			if v := c.num(name, 0); v != 0 && len(e.Points) > 0 {
				p.add(r, synth.Modulator{Source: src, Dest: d.dest, Amount: v * d.scale})
				used = true
			}
			for _, ref := range p.ccRefs(c, name) {
				if ref.value != 0 && len(e.Points) > 0 {
					p.add(r, synth.Modulator{Source: src, AmountSource: ref.input(), Dest: d.dest, Amount: ref.value * d.scale})
					used = true
				}
			}
		}
		if p.egAmplitude(c, r, pre+"_amplitude", src, len(e.Points) > 0) {
			used = true
		}
		if len(e.Points) > 0 && p.eqDepths(c, r, pre+"_", src) {
			used = true
		}
		if used {
			r.Envelopes = append(r.Envelopes, e)
			for _, m := range p.egNoteOn(c, pre, int(idx), len(e.Points)) {
				p.add(r, m)
			}
		}
	}
}

// egAmplitude adds the modulators of egN_amplitude (percent), which
// multiplies the gain by the amplitude times the envelope level: sforzando
// 1.982 plays eg1_amplitude=50 over a rise from 0 to 1 in 1 s at -32.03,
// -18.06, -12.04, -8.52 and -6.01 dB at 0.05, 0.25, 0.5, 0.75 and 1.2 s,
// 0.5 times the level (tag C: matches the sforzando render, and sfizz
// agrees), and 100 at the level. A level below 0 is
// silent; no reference renders it (tag U, the earlier behaviour kept). See
// gainProduct for the controller forms. It reports whether it added a
// modulator.
func (p *parser) egAmplitude(c *conv, r *synth.Region, name string, src synth.ModInput, points bool) bool {
	if !points {
		return false
	}
	return p.gainProduct(c, r, name, src, func(l float64) float64 { return math.Max(l, 0) })
}
