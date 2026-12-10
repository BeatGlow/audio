package sfz

import (
	"math"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/synth"
)

// fadeGain is the crossfade gain at position t from 0 (silent) to 1 (full),
// linear in amplitude for the "gain" curve and equal power for "power".
func fadeGain(t float64, power bool) float64 {
	t = clamp(t, 0, 1)
	if power {
		return math.Sqrt(t)
	}
	return t
}

// fadeCurve reads xf_keycurve, xf_velcurve or xf_cccurve: true for power,
// the default, false for gain.
func (c *conv) fadeCurve(name string) bool {
	s, ok := c.get(name)
	if !ok {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "power":
		return true
	case "gain":
		return false
	}
	bump(&c.p.l.info.Invalid, name)
	return true
}

// fadeAtten adds a modulator on src whose attenuation is that of the fade
// gain at each input, at most silenceDB. in is the fade in from lo to hi,
// otherwise the fade out from lo (full) to hi (silent). Inputs run over 0
// to 127.
func (p *parser) fadeAtten(r *synth.Region, src synth.ModSource, cc uint8, in bool, lo, hi float64, power bool) {
	if hi <= lo {
		return
	}
	s, ok := shapedTable(func(i int) float64 {
		t := (float64(i) - lo) / (hi - lo)
		if !in {
			t = 1 - t
		}
		return gainDB(100 * fadeGain(t, power))
	})
	if !ok {
		return
	}
	p.add(r, synth.Modulator{
		Source: synth.ModInput{Source: src, CC: cc, Table: s.table, Bipolar: s.bipolar},
		Dest:   synth.ModDestAttenuation, Amount: s.amount,
	})
}

// crossfades adds the key, velocity and controller crossfades. The fade in
// ranges default to 0 to 0 and the fade out ranges to 127 to 127, which are
// no fade. An empty or reversed range is ignored.
func (p *parser) crossfades(c *conv, r *synth.Region) {
	keyPower := c.fadeCurve("xf_keycurve")
	velPower := c.fadeCurve("xf_velcurve")
	ccPower := c.fadeCurve("xf_cccurve")
	both := func(prefix string, def func(string, int) float64, src synth.ModSource, cc uint8, power bool, suffix string) {
		p.fadeAtten(r, src, cc, true,
			def("xfin_lo"+prefix+suffix, 0), def("xfin_hi"+prefix+suffix, 0), power)
		p.fadeAtten(r, src, cc, false,
			def("xfout_lo"+prefix+suffix, 127), def("xfout_hi"+prefix+suffix, 127), power)
	}
	num := func(name string, def int) float64 { return c.num(name, float64(def)) }
	key := func(name string, def int) float64 { return float64(c.note(name, def)) }
	both("key", key, synth.ModSourceKey, 0, keyPower, "")
	both("vel", num, synth.ModSourceVelocity, 0, velPower, "")

	seen := map[int]bool{}
	for _, name := range c.names() {
		rest := ""
		for _, pre := range []string{"xfin_locc", "xfin_hicc", "xfout_locc", "xfout_hicc"} {
			if s, ok := strings.CutPrefix(name, pre); ok {
				rest = s
			}
		}
		n, err := strconv.Atoi(rest)
		if rest == "" || err != nil || strconv.Itoa(n) != rest || seen[n] {
			continue
		}
		seen[n] = true
		src, cc, ok := ccSource(n)
		if !ok || rawSource(src) {
			continue
		}
		both("cc", num, src, cc, ccPower, rest)
	}
}
