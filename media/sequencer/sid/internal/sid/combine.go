package sid

import "sync"

// Combined waveforms.
//
// With more than one waveform selected the real chips do not output the AND
// of the waveforms. Every output line has one selector transistor per
// waveform. A waveform bit that is 0 pulls its line low, and the lines are
// connected to each other through the selectors, so a low line pulls its
// neighbors down as well, with a strength that falls with the distance.
// Pulse connects all lines, triangle connects adjacent lines and grounds the
// LSB, and with sawtooth and triangle together the triangle XOR is disabled
// so the triangle path is the sawtooth shifted left by one. The strength
// depends on the model (W: libsidplayfp combined-waveforms README, the
// "Waveform selector" and noise write-back notes; SID_schematics wiki,
// waveform selector pages; 6502.org thread "Understanding the SID"; VICE
// bugs 746 and 1887). None of them gives numbers.
//
// The pressure model below is our own form (C). Its parameters in combFits
// are fitted to OSC3 reads of libresidfp 1.3.0, driven as a black box by
// the sidregs harness (see combine_ref_test.go), which is only a reference
// for the numbers (W: libresidfp 1.3.0, black box). A line whose input bit
// is 0 is low. A line whose input bit is 1 stays high when the pull-down
// pressure from the 0 bits of the other lines is below its threshold:
//
//	P(i) = r * sum over 0 bits j > i of up^(j-i-1)  +  sum over 0 bits j < i of dn^(i-j-1)
//	out(i) = in(i) && P(i) < t(i)
//
// Lines above and below a line weigh differently. The parameters are per
// model and per waveform combination (see combFits). The thresholds were
// fitted on lines 4 to 11, the lines OSC3 shows; lines 0 to 3 take the
// threshold of line 4, which is an extrapolation (C).
//
// The noise selector grounds the lines whose noise bit is 0 (lines 0 to 3
// always) but connects no lines to each other, so a combination with noise
// uses the network of the same combination without noise on the AND input.
// Pulse with noise is the network of pulse alone, which has its own
// parameters; triangle or sawtooth alone with noise is the AND. The reads of
// the reference agree: with a frozen oscillator the first OSC3 read after
// selecting a noise combination is the table of the combination without
// noise for 6581 and 8580, and pulse with noise fits the formula exactly.
//
// In is the AND of the selected waveform words (the sawtooth shifted left
// by one stands for the triangle when both are selected), so the output is a
// function of one 12-bit value per model and selection. The tables for that
// function are built on first use.

// combFit is the parameter set of one model and waveform combination.
type combFit struct {
	up, dn float64 // decay per line of the pull-down from lines above and below
	r      float64 // weight of the lines above relative to the lines below
	t      [12]float64
}

// fitSel lists the combinations of waveforms that have parameters, as Sel*
// bits.
var fitSel = [...]uint8{
	SelTriangle | SelSawtooth,
	SelTriangle | SelPulse,
	SelSawtooth | SelPulse,
	SelTriangle | SelSawtooth | SelPulse,
	SelPulse | SelNoise,
}

// noiseSel lists the combinations with noise that use the table of the
// combination without noise.
var noiseSel = [...]uint8{
	SelTriangle | SelSawtooth | SelNoise,
	SelTriangle | SelPulse | SelNoise,
	SelSawtooth | SelPulse | SelNoise,
	SelTriangle | SelSawtooth | SelPulse | SelNoise,
}

// build returns the output word for every input word.
func (p *combFit) build() *[4096]uint16 {
	var pwUp, pwDn [12]float64
	pwUp[0], pwDn[0] = 1, 1
	for k := 1; k < 12; k++ {
		pwUp[k] = pwUp[k-1] * p.up
		pwDn[k] = pwDn[k-1] * p.dn
	}
	t := new([4096]uint16)
	for s := 1; s < 4096; s++ {
		var out uint16
		for i := 0; i < 12; i++ {
			if s>>i&1 == 0 {
				continue
			}
			var pr float64
			for j := i + 1; j < 12; j++ {
				if s>>j&1 == 0 {
					pr += float64(p.r * pwUp[j-i-1]) // conversion: no fused multiply-add, same table on every CPU
				}
			}
			for j := 0; j < i; j++ {
				if s>>j&1 == 0 {
					pr += pwDn[i-j-1]
				}
			}
			if pr < p.t[i] {
				out |= 1 << i
			}
		}
		t[s] = out
	}
	return t
}

var fitTabs [2]struct {
	once sync.Once
	t    [16]*[4096]uint16
}

// fitTables returns the output tables of a model, indexed by the Sel* bits.
// An entry is nil for a selection that has no table (a single waveform).
func fitTables(m Model) *[16]*[4096]uint16 {
	f := &fitTabs[m]
	f.once.Do(func() {
		for _, sel := range fitSel {
			p := combFits[m][sel]
			f.t[sel] = p.build()
		}
		for _, sel := range noiseSel {
			f.t[sel] = f.t[sel&^SelNoise]
		}
	})
	return &f.t
}

// fitInput returns the input word of a combination of waveforms: the AND of
// the selected waveforms, with the triangle path of sawtooth plus triangle
// replaced by the sawtooth shifted left by one.
func fitInput(sel uint8, w Waves) uint16 {
	r := uint16(0xfff)
	if sel&SelTriangle != 0 {
		if sel&SelSawtooth != 0 {
			r &= w.Sawtooth << 1
		} else {
			r &= w.Triangle
		}
	}
	if sel&SelSawtooth != 0 {
		r &= w.Sawtooth
	}
	if sel&SelPulse != 0 {
		r &= w.Pulse
	}
	if sel&SelNoise != 0 {
		r &= w.Noise
	}
	return r & 0xfff
}

// CombineFitted is the [Combiner] of the fitted model of combined waveforms,
// the default of [New]. Triangle with noise and sawtooth with noise have no
// table: the reference gives their AND.
func CombineFitted(m Model, sel uint8, w Waves) uint16 {
	t := fitTables(m)[sel&15]
	s := fitInput(sel, w)
	if t == nil {
		return s
	}
	return t[s]
}
