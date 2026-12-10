package sid

import "sync"

// DAC models of the SID analog stage.
//
// The waveform, envelope and filter cutoff converters of both chips are R-2R
// resistor ladders (poly-silicon). Each bit drives one ladder node through a
// "leg" resistor of ratio r = 2R/R (driver output impedance included). The
// nodes are chained by the series resistor R, and the most significant node
// is the output. An ideal ladder has r = 2 and a 2R termination on the least
// significant node, which makes every bit weigh exactly twice the one below
// it. Two deviations make the real converters nonlinear (W: SID_schematics
// wiki, 6581-DACs and 8580-DACs pages; 6502.org thread "Understanding the
// SID"):
//
//   - the leg ratio is not 2 (it includes the driver impedance);
//   - the 6581 ladders lack the terminator on the least significant node
//     ("missing terminator", drfiemost in the 6502.org thread).
//
// With r above 2 each bit weighs less than twice the one below it, so the
// sum of the lower bits can exceed the next bit and the transfer function
// steps down at the major carries (for example 0x7FF to 0x800). The model
// solves the ladder by nodal analysis once per converter and builds the
// table by superposition, because the network is linear in the driver
// levels.
//
// Sources, by title:
//
//   - W: libsidplayfp SID_schematics wiki (Nini, Mueller et al.), pages
//     6581-DACs and 8580-DACs: ladder topology, the Ry pull-up, and the
//     leg ratios with driver impedance (6581 waveform and envelope 2.02,
//     6581 cutoff 1.879, 8580 waveform 1.986, 8580 envelope 1.979). The 6581
//     cutoff DAC is 12 bits wide with the most significant bit tied high
//     and 11 bits writable. The 8580 cutoff DAC is 12 bits wide with the
//     least significant bit forced on when the 11 register bits are zero.
//   - W: 6502.org forum thread "Understanding the SID": the missing
//     terminator on the 6581 ladders.
//   - W: Yannes interview (1996): 12-bit waveform DAC, 8-bit multiplying
//     envelope DAC, 4-bit final volume DAC, digi through the volume
//     register.
//
// The ladder form (r, open or equal termination, no Ry) is our choice (C).
// The waveform and envelope ladder parameters are our own fit against
// black-box measurements of the libresidfp 1.3.0 output (W: libresidfp
// 1.3.0, black box; method at the ladder variables below). The wiki ratios
// did not reproduce the measurement: they include an Ry model we do not
// need, and the measured weights of the 6581 fit r about 2.19 with no
// termination (the 2.20 figure of an earlier emulator quoted in the 6502.org
// thread), the 8580 fits r within 0.2 percent of 2 with a termination.

// ladder is an R-2R ladder converter. Resistances are in units of the series
// resistor R.
type ladder struct {
	bits int
	// leg is the resistance from each ladder node to its driver (2R/R).
	leg float64
	// term is the resistance from the least significant node to ground.
	// Zero means the node is left open (missing terminator).
	term float64
}

// weights returns the contribution of each driver, bit 0 first, to the
// voltage of the output node when that driver is high (1) and the others are
// low (0). The nodal equations G v = b are symmetric and tridiagonal.
// Driver i adds 1/leg to b[i], so v[out] = sum(b[i] * Ginv[out][i]) and
// Ginv[out][i] is x[i] of G x = e[out].
func (l ladder) weights() []float64 {
	n := l.bits
	diag := make([]float64, n)
	for i := range diag {
		diag[i] = 1 / l.leg
		if i > 0 {
			diag[i]++
		}
		if i < n-1 {
			diag[i]++
		}
	}
	if l.term > 0 {
		diag[0] += 1 / l.term
	}
	// Thomas algorithm for a tridiagonal matrix with off-diagonal -1 and
	// right-hand side e[n-1].
	rhs := make([]float64, n)
	rhs[n-1] = 1
	c := make([]float64, n)
	if n > 1 {
		c[0] = -1 / diag[0]
	}
	rhs[0] /= diag[0]
	for i := 1; i < n; i++ {
		den := diag[i] + c[i-1] // diag - (-1)*c[i-1]
		if i < n-1 {
			c[i] = -1 / den
		}
		rhs[i] = (rhs[i] + rhs[i-1]) / den
	}
	for i := n - 2; i >= 0; i-- {
		rhs[i] -= c[i] * rhs[i+1]
	}
	for i := range rhs {
		rhs[i] /= l.leg
	}
	return rhs
}

// table fills dst, which must hold 1<<bits entries, with the output level of
// every input code scaled so that code 0 gives 0 and the all-ones code gives
// 1. The level is the sum of the weights of the set bits (superposition).
func (l ladder) table(dst []float32) {
	w := l.weights()
	var total float64
	for _, v := range w {
		total += v
	}
	lv := make([]float64, 1, len(dst))
	for i := 0; i < l.bits; i++ {
		for _, v := range lv[:1<<i] {
			lv = append(lv, v+w[i])
		}
	}
	for c, v := range lv {
		dst[c] = float32(v / total)
	}
	dst[len(dst)-1] = 1
}

// Fitted ladder parameters. Method: libresidfp 1.3.0 driven as a black box
// (sidregs, filter off, raw output at one sample per cycle, volume 15,
// envelope sustained at 0xFF). The waveform DAC was read with a sawtooth
// ramp of one code per 64 cycles through all 4096 codes, the envelope DAC
// with the attack ramp of a constant full-scale waveform (pulse with test
// bit). The reference output has a slow DC blocker (time constant about
// 130000 cycles) and uniform noise of about 15 least significant bits of
// 16, so the per-code average of a hold, the blocker modeled as a one-pole
// high-pass and a smooth baseline of degree 9 were fitted together with 12
// (8) bit weights. The weights were then fitted by least squares with r and
// the termination (open or equal to the leg) as free parameters.
var (
	// 6581 waveform DAC: r 2.193, no terminator (fit of the bit weights of
	// a slow sawtooth ramp, relative error of the weights 3e-4 of full
	// scale).
	ladder6581Wave = ladder{bits: 12, leg: 2.193}
	// 6581 envelope DAC: r 2.188, no terminator.
	ladder6581Env = ladder{bits: 8, leg: 2.188}
	// 8580 waveform DAC: r 1.996 with a terminator equal to the leg.
	ladder8580Wave = ladder{bits: 12, leg: 1.996, term: 1.996}
	// 8580 envelope DAC: r 2.000 with a terminator equal to the leg. The
	// SID_schematics wiki (W) gives the LSB end tied to the virtual ground
	// through 105.36k and a FET of 378 ohms, which is a termination of the
	// same order.
	ladder8580Env = ladder{bits: 8, leg: 2.000, term: 2.000}
	// Cutoff DACs are NOT fitted. The filter cannot be isolated from the
	// cutoff curve with the filter model off. 6581: leg ratio 1.879 (W:
	// SID_schematics wiki, 6581-DACs page), no terminator by analogy with
	// the other 6581 ladders (C).
	ladder6581Cutoff = ladder{bits: 12, leg: 1.879}
	// 8580: the wiki gives no ratio for the cutoff DACs and the measured
	// cutoff is a straight line within 3 percent (W: Lankila, "6581
	// distortion" page), so an ideal ladder (C).
	ladder8580Cutoff = ladder{bits: 12, leg: 2, term: 2}
)

type dacTables struct {
	once   sync.Once
	wave   [4096]float32
	env    [256]float32
	cutoff [2048]float32
}

var dacs [2]dacTables

func (t *dacTables) build(m Model) {
	t.once.Do(func() {
		if m == Model8580 {
			ladder8580Wave.table(t.wave[:])
			ladder8580Env.table(t.env[:])
			// The 12th (least significant) cutoff DAC bit is forced on when
			// the 11 register bits are zero (W: SID_schematics wiki,
			// 8580-DACs page). The register bits drive DAC bits 11 to 1.
			var lv [4096]float32
			ladder8580Cutoff.table(lv[:])
			for fc := range t.cutoff {
				code := fc << 1
				if fc == 0 {
					code = 1
				}
				t.cutoff[fc] = lv[code]
			}
			return
		}
		ladder6581Wave.table(t.wave[:])
		ladder6581Env.table(t.env[:])
		// DAC bit 11 is tied high, the register bits drive bits 10 to 0
		// (W: SID_schematics wiki, 6581-DACs page).
		var lv [4096]float32
		ladder6581Cutoff.table(lv[:])
		for fc := range t.cutoff {
			t.cutoff[fc] = lv[0x800|fc]
		}
	})
}

func dacFor(m Model) *dacTables {
	t := &dacs[0]
	if m == Model8580 {
		t = &dacs[1]
	}
	t.build(m)
	return t
}

// waveDAC returns the level of the 12-bit waveform DAC for every waveform
// code. Code 0 gives 0 and code 0xFFF gives 1. The table is shared and must
// not be modified.
func waveDAC(m Model) *[4096]float32 { return &dacFor(m).wave }

// envDAC returns the level of the 8-bit envelope (multiplying) DAC for every
// envelope code, as a fraction of its reference: code 0 gives 0 and code 255
// gives 1. The table is shared and must not be modified.
func envDAC(m Model) *[256]float32 { return &dacFor(m).env }

// cutoffDAC returns the level of the filter cutoff DAC for every 11-bit FC
// code, as a fraction of the all-ones 12-bit code, before the filter's own
// cutoff curve. On the 6581 the DAC's top bit is tied high, so the table
// runs from about 0.5 to 1. On the 8580 it runs from about 0 to 1, with the
// forced LSB at FC 0. The table is shared and must not be modified.
func cutoffDAC(m Model) *[2048]float32 { return &dacFor(m).cutoff }

// Volume DC fit. With every voice silent the master volume register still
// moves the output, because the voice outputs sit at a DC level that the
// final 4-bit volume stage scales (the $D418 digi effect; W: Yannes
// interview, 1996). The measured shape of that DC against the volume
// setting is not linear on the 6581 (it compresses, 0.0962 per step at the
// bottom and 0.0693 at the top) and linear on the 8580. The sources give no
// numbers; the quadratic form is our choice (C) and its coefficients are our
// fit of the libresidfp 1.3.0 output (W, black box as above), filter off, in
// units of the swing of one full voice (waveform 0xFFF, envelope 0xFF) at
// volume 15, relative to volume 0. Fit residual at most 0.1 percent of that
// swing on the 6581 and 0.04 percent on the 8580. The 6581 value with the
// filter on and no voice routed is 9 percent lower; the 8580 is unchanged.
//
// DC(v) = a*v + b*v*v.
var volumeFit = [2]struct{ a, b float32 }{
	Model6581: {0.09672, -0.000969},
	Model8580: {-0.018448, 0.0000165},
}

// volumeDC returns the DC level the master volume setting adds with all
// voices silent, relative to volume 0 and in units of a full voice swing at
// volume 15. Only the low 4 bits of vol are used.
func volumeDC(m Model, vol uint8) float32 {
	v := float32(vol & 15)
	f := volumeFit[Model6581]
	if m == Model8580 {
		f = volumeFit[Model8580]
	}
	return v * (f.a + f.b*v)
}
