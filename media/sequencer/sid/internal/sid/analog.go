package sid

import "math"

// Analog output stage of the SID and the C64 board behind it.
//
// Signal path, per cycle:
//
//	voice i:   v_i = wave*env product of the DAC levels, plus the voice DC
//	routing:   Route bits send a voice into the filter, the others to the mixer
//	filter:    state-variable filter, LP/BP/HP taps chosen by Mode
//	mixer:     (direct voices + filter taps) * volume/15 + volume stage DC
//	board:     first-order low pass and first-order high pass (DC block)
//	output:    scaled to int32, 1.0 is 32768
//
// Sources, by title:
//
//   - S: MOS 6581 data sheet (Commodore, 1982) and R. Yannes, "Sound
//     interface circuit", US patent 4,677,890; W: the Yannes interview of
//     August 1996. Together they give the state-variable topology with a
//     two-integrator loop, FET resistors that set the cutoff, the 4-bit
//     resonance ladder feeding the high-pass node back, LP/BP/HP taps
//     summed by the mode bits, per voice routing, the final 4-bit
//     multiplying DAC (volume) and the DC path that digi players use.
//     Transfer functions below are derived from that topology.
//   - W: libsidplayfp SID_schematics wiki (die analysis): the 6581 uses
//     self-biased NMOS inverters and FET resistors with a cutoff that follows
//     the signal level, the 8580 uses real op-amps and a near linear
//     cutoff-to-frequency map.
//   - W: A. Lankila, "6581 distortion" page (2008): the hypothesis that the
//     FET conductance of the integrators rises with the signal voltage.
//     Tested against the reference and not modeled (see below).
//   - W: SID_schematics wiki and Dag Lem's reDIP-SID research files: the
//     board output stage is an RC low pass (10 kOhm, 1000 pF, corner
//     15.9 kHz) and a DC blocking capacitor into the load. Not checked
//     against the C64 service manual 314001-02 schematic (U).
//
// The model form (the signal path above and the curves in [analogParams])
// is our choice (C). Every number in [analogDefaults] is a fit of this
// model against the output of libresidfp 1.3.0 used as a black box (W:
// libresidfp 1.3.0, black box; method at analogDefaults, harness in
// analog_ref_test.go), except where a comment names a source. No number is
// taken from emulator source.

// PAL and NTSC clock rates in Hz, as the harness and the CPU model use them.
const (
	clockPAL  = 985248
	clockNTSC = 1022730
)

// outScale is the int32 value of an analog level of 1.0. A single voice at
// full amplitude and volume 15 is about 0.2 to 0.3, loud tunes peak below 1,
// so the result needs 17 bits and stays inside int32 with margin.
const outScale = 32768

// analogParams are the parameters of the analog stage of one model. All
// levels are in units of the analog output at volume 15, where 1.0 is full
// scale of the int32 output (see outScale).
type analogParams struct {
	// Voice output: v = (vWave*w + vEnv)*e, with w and e the DAC levels
	// (0..1) of waveform and envelope. vWave is one full voice swing; vEnv is
	// the offset the envelope DAC adds at wave 0.
	vWave, vEnv float64
	// inDC is added to the filter input for each voice routed to the filter
	// (a silent voice still sits at a DC level that the filter passes).
	inDC float64
	// outDC is the output level at volume 0 before the board filter.
	outDC float64

	// Cutoff curve: f = fMin + fSlope*d*ln(1+exp((x-fX0)/d)) Hz with x the
	// cutoff DAC level. For d much smaller than the range this is a straight
	// line above fX0 (8580); a larger d rounds the knee (6581 FET).
	fMin, fSlope, fX0, fD float64
	// fLow is the lowest cutoff in Hz (the 8580 at FC 0 stays above the
	// straight line, where its DAC forces the least significant bit on).
	fLow float64
	// 1/Q of resonance code r is rq0*exp(-rqK*r): the 4-bit ladder gives a
	// Q that rises by a constant factor per step.
	rq0, rqK float64
	// Gains of the taps, signs included: the filter inverts LP and HP.
	tapLP, tapBP, tapHP float64
	// hpFloor is the part of the filter input that reaches the HP tap
	// unfiltered, with the same sign as the HP response below the cutoff.
	// It stands for the finite DC gain of the integrators.
	hpFloor float64
	// bpFloor is the same for the BP tap.
	bpFloor float64
	// Output offset of each tap while its mode bit is set.
	dcLP, dcBP, dcHP float64
	// Filter input gain.
	inGain float64

	// Board: time constants in seconds.
	extLP, extHP float64
}

// analogDefaults are the fitted parameters. Method, for every number below:
// libresidfp 1.3.0 is driven as a black box through its public API with
// register logs written for the purpose (sidregs, one output sample per
// cycle) and our model replays the same log. The voice and DC levels are
// fits of constant inputs through every route and mode (TestFitStatic), the
// board filter a fit of the step response of a volume change (TestFitBoard),
// the cutoff curve, the tap gains, the floors and the resonance a fit of 1/3
// octave band levels of the filter output for white-ish noise input (voice 1
// noise at the highest frequency, 100 Hz to 14 kHz) with Nelder-Mead
// (TestFitCurve, TestFitTaps). The DAC tables are those of dac.go.
// Numbers that name a source below are compared with it; the others are fits
// (W, as above).
//
//   - extLP 10.27 us: the fit; the C64 board has 10 kOhm and 1000 pF (W:
//     SID_schematics wiki, reDIP-SID; U: not verified against the
//     schematic), which is 10 us.
//   - extHP 0.130 s: the fit (corner 1.2 Hz). The reference models a high
//     load impedance. A real board with a 10 uF coupling capacitor into 1 kOhm
//     to 10 kOhm has a corner between 1.6 and 16 Hz.
//   - 8580 cutoff: a straight line of 6.9 Hz per FC step (the data sheet
//     law of 5.8 Hz per step is for a 2200 pF capacitor, S: US patent
//     4,677,890; W: Lankila gives 6 Hz per step for measured 8580s).
//   - 6581 cutoff: a FET knee on the DAC level: nearly flat at about 260 Hz
//     up to FC 0x100, then a straight rise of 58 kHz per unit of DAC level
//     (the DAC runs from 0.5 to 1, so the top is above 20 kHz), with the
//     knee rounded by fD. The shape agrees with the description of the 6581
//     curve as strongly nonlinear (W: Lankila; Ultimate SID Collection
//     FAQ). Chips vary: this is one typical curve, and fMin, fSlope, fX0
//     and fD are the parameters to change.
//   - rq0, rqK: the fit gives a smooth table, Q rising by a constant factor
//     per resonance step: Q(0) 0.46 and 0.71, Q(15) 1.56 and 2.58 for 6581
//     and 8580. No source gives values. The exponential form is our
//     choice (C).
//   - hpFloor, bpFloor: the HP and BP taps of the reference do not fall off
//     as fast as 12 and 6 dB per octave below the cutoff. The excess is flat
//     at about -35 dB (8580 HP) and -22 dB (6581 HP), -38 and -18 dB for
//     BP. It is modeled as a share of the input, standing for the finite DC
//     gain of the integrators (Yannes calls the 6581 amplifiers poor, W:
//     interview 1996). The floor model is our choice (C).
//   - Level dependence of the 6581 cutoff (W: Lankila, hypothesis): the
//     reference shows at most 2 dB of tilt for a halved input level, so it
//     is not modeled.
var analogDefaults = [2]analogParams{
	Model6581: {
		vWave: 0.2647, vEnv: 0.0369, inDC: 0.121, outDC: -0.4321,
		fMin: 260.8, fSlope: 57972, fX0: 0.6117, fD: 0.02682, fLow: 1,
		hpFloor: 0.0795, bpFloor: 0.1340,
		rq0: 2.184, rqK: 0.08169,
		tapLP: -0.8718, tapBP: 0.8930, tapHP: -0.6253,
		dcLP: 0.0152, dcBP: -0.0373, dcHP: -0.036,
		inGain: 1,
		extLP:  10.27e-6, extHP: 0.130,
	},
	Model8580: {
		vWave: 0.2246, vEnv: -0.1186, inDC: -0.0235, outDC: -0.1763,
		fMin: -5.65, fSlope: 14850, fX0: 0, fD: 0.001, fLow: 32,
		hpFloor: 0.0177, bpFloor: 0.0130,
		rq0: 1.4031, rqK: 0.08584,
		tapLP: -0.9993, tapBP: 1.0297, tapHP: -1.0200,
		dcLP: -0.0062, dcBP: 0.0035, dcHP: 0.0017,
		inGain: 1,
		extLP:  10.27e-6, extHP: 0.130,
	},
}

// AnalogMixer is the analog output stage. It keeps the filter and board
// state between blocks and is not safe for concurrent use.
type AnalogMixer struct {
	model Model
	p     analogParams
	rq    [16]float64   // 1/Q per resonance code
	wtab  [4096]float32 // voice level of a waveform code: vWave*DAC+vEnv
	clock float64

	// Coefficients for the current register values.
	cutoff    uint16
	cutoffOK  bool
	w         float64 // integrator step per cycle, 2*pi*f0/clock
	aLP, aHP  float64
	lp, bp    float64 // filter state
	extY, hpX float64 // low-pass output, previous low-pass output
	hpY       float64 // high-pass output
}

// NewAnalogMixer returns the analog stage for a model with the PAL clock.
func NewAnalogMixer(m Model) *AnalogMixer {
	a := &AnalogMixer{model: m, clock: clockPAL}
	a.setParams(analogDefaults[m&1])
	a.SetClock(clockPAL)
	return a
}

// SetClock sets the chip clock in Hz. The analog parts are fixed in Hz, so
// the per-cycle coefficients depend on it.
func (a *AnalogMixer) SetClock(hz float64) {
	a.clock = hz
	a.aLP = 1 - math.Exp(-1/(a.p.extLP*hz))
	a.aHP = math.Exp(-1 / (a.p.extHP * hz))
	a.cutoffOK = false
}

// setParams replaces the parameters (used by the fit tests).
func (a *AnalogMixer) setParams(p analogParams) {
	a.p = p
	for r := range a.rq {
		a.rq[r] = p.rq0 * math.Exp(-p.rqK*float64(r))
	}
	wd := waveDAC(a.model)
	for c := range a.wtab {
		a.wtab[c] = float32(p.vWave)*wd[c] + float32(p.vEnv)
	}
	a.SetClock(a.clock)
}

// cutoffHz is the filter cutoff frequency for an 11-bit FC code.
func (a *AnalogMixer) cutoffHz(fc uint16) float64 {
	x := float64(cutoffDAC(a.model)[fc&0x7ff])
	p := &a.p
	return math.Max(p.fMin+p.fSlope*p.fD*softplus((x-p.fX0)/p.fD), p.fLow)
}

// softplus is ln(1+e^x), written to stay finite for large x.
func softplus(x float64) float64 {
	if x > 30 {
		return x
	}
	return math.Log1p(math.Exp(x))
}

// MixBlock implements [Mixer].
func (a *AnalogMixer) MixBlock(b *Block, out []int32) {
	n := len(out)
	p := &a.p
	if !a.cutoffOK || a.cutoff != b.Cutoff {
		a.cutoff, a.cutoffOK = b.Cutoff, true
		a.w = 2 * math.Pi * a.cutoffHz(b.Cutoff) / a.clock
	}
	ed := envDAC(a.model)
	w := a.w
	rq := a.rq[b.Resonance&15]
	route, mode := b.Route, b.Mode
	vol := float64(b.Volume&15) / 15
	dc := p.outDC + float64(volumeDC(a.model, b.Volume))*p.vWave
	var tLP, tBP, tHP, filtDC float64
	if mode&ModeLowPass != 0 {
		tLP = p.tapLP
		filtDC += p.dcLP
	}
	if mode&ModeBandPass != 0 {
		tBP = p.tapBP
		filtDC += p.dcBP
	}
	if mode&ModeHighPass != 0 {
		tHP = p.tapHP
		filtDC += p.dcHP
	}
	// Per voice: kd is 1 when the voice goes to the mixer, kf when it goes into
	// the filter. A voice left out by 3 OFF has neither.
	var kd, kf [3]float32
	var routed float64
	for v := range kd {
		if route&(1<<v) != 0 {
			kf[v] = float32(p.inGain)
			routed++
		} else {
			kd[v] = float32(vol)
		}
	}
	if mode&ModeVoice3Off != 0 && route&RouteVoice3 == 0 {
		kd[2] = 0
	}
	// inDC is the DC level of each routed voice, in the filter input.
	inOff := routed * p.inDC * p.inGain
	// Tap gains with the volume folded in. The output is
	//   x = vol*(direct + tLP*lp + tBP*(bp+bpFloor*in) + tHP*(hp-hpFloor*in) + filtDC) + dc
	// where the voice levels in direct already carry vol.
	gLP, gBP, gHP := vol*tLP, vol*tBP, vol*tHP
	gIn := vol * (tBP*p.bpFloor - tHP*p.hpFloor)
	base := vol*filtDC + dc
	wv0, wv1, wv2 := b.Wave[0][:n], b.Wave[1][:n], b.Wave[2][:n]
	ev0, ev1, ev2 := b.Env[0][:n], b.Env[1][:n], b.Env[2][:n]
	tab := &a.wtab
	lp, bp := a.lp, a.bp
	hx, hy, ey := a.hpX, a.hpY, a.extY
	aLP, aHP := a.aLP, a.aHP
	// The integrator update with the high-pass node substituted:
	//   bp' = bp + w*(in - lp - rq*bp) = (1 - w*rq)*bp + w*(in - lp)
	//   lp' = lp + w*bp'
	// has a shorter dependency chain per cycle than computing hp first.
	kb := 1 - w*rq
	idle := route&7 == 0 && lp == 0 && bp == 0
	for i := 0; i < n; i++ {
		s0 := tab[wv0[i]&0xfff] * ed[ev0[i]]
		s1 := tab[wv1[i]&0xfff] * ed[ev1[i]]
		s2 := tab[wv2[i]&0xfff] * ed[ev2[i]]
		x := float64(kd[0]*s0+kd[1]*s1+kd[2]*s2) + base
		if !idle {
			in := float64(kf[0]*s0+kf[1]*s1+kf[2]*s2) + inOff
			hp := in - lp - rq*bp
			bp = kb*bp + w*(in-lp)
			lp += w * bp
			x += gLP*lp + gBP*bp + gHP*hp + gIn*in
		}
		ey += (x - ey) * aLP
		hy = aHP * (hy + ey - hx)
		hx = ey
		// Round to nearest: the offset keeps the argument positive, so the
		// conversion truncates toward minus infinity.
		out[i] = int32(hy*outScale+(1<<20+0.5)) - 1<<20
	}
	if math.Abs(lp) < 1e-12 && math.Abs(bp) < 1e-12 {
		lp, bp = 0, 0
	}
	a.lp, a.bp = lp, bp
	a.extY, a.hpX, a.hpY = ey, hx, hy
}

// reset clears the filter and board state.
func (a *AnalogMixer) reset() {
	a.lp, a.bp, a.extY, a.hpX, a.hpY = 0, 0, 0, 0, 0
}
