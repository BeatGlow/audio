package loudness

const peakTaps = 12

type peakFIR [peakTaps][4]float64

func referencePeakCoefficients() peakFIR {
	// ITU-R BS.1770-5 Annex 2, section 3, lists these taps for the
	// 4x true-peak interpolator. Phases 2 and 3 reverse phases 1 and 0.
	const (
		phase0Tap0  = 0.0017089843750
		phase0Tap1  = 0.0109863281250
		phase0Tap2  = -0.0196533203125
		phase0Tap3  = 0.0332031250000
		phase0Tap4  = -0.0594482421875
		phase0Tap5  = 0.1373291015625
		phase0Tap6  = 0.9721679687500
		phase0Tap7  = -0.1022949218750
		phase0Tap8  = 0.0476074218750
		phase0Tap9  = -0.0266113281250
		phase0Tap10 = 0.0148925781250
		phase0Tap11 = -0.0083007812500

		phase1Tap0  = -0.0291748046875
		phase1Tap1  = 0.0292968750000
		phase1Tap2  = -0.0517578125000
		phase1Tap3  = 0.0891113281250
		phase1Tap4  = -0.1665039062500
		phase1Tap5  = 0.4650878906250
		phase1Tap6  = 0.7797851562500
		phase1Tap7  = -0.2003173828125
		phase1Tap8  = 0.1015625000000
		phase1Tap9  = -0.0582275390625
		phase1Tap10 = 0.0330810546875
		phase1Tap11 = -0.0189208984375
	)
	// Each row contains the four phase weights for one input sample.
	return peakFIR{
		{phase0Tap0, phase1Tap0, phase1Tap11, phase0Tap11},
		{phase0Tap1, phase1Tap1, phase1Tap10, phase0Tap10},
		{phase0Tap2, phase1Tap2, phase1Tap9, phase0Tap9},
		{phase0Tap3, phase1Tap3, phase1Tap8, phase0Tap8},
		{phase0Tap4, phase1Tap4, phase1Tap7, phase0Tap7},
		{phase0Tap5, phase1Tap5, phase1Tap6, phase0Tap6},
		{phase0Tap6, phase1Tap6, phase1Tap5, phase0Tap5},
		{phase0Tap7, phase1Tap7, phase1Tap4, phase0Tap4},
		{phase0Tap8, phase1Tap8, phase1Tap3, phase0Tap3},
		{phase0Tap9, phase1Tap9, phase1Tap2, phase0Tap2},
		{phase0Tap10, phase1Tap10, phase1Tap1, phase0Tap1},
		{phase0Tap11, phase1Tap11, phase1Tap0, phase0Tap0},
	}
}

type truePeak struct {
	history [peakTaps - 1]float64
	peak    float64
}

// samples reserves its first peakTaps-1 entries for the preceding block's tail.
func (p *truePeak) add(samples []float64, coefficients *peakFIR) {
	if len(samples) == len(p.history) {
		return
	}
	copy(samples, p.history[:])
	p.peak = max(p.peak, interpolatedPeak(samples, coefficients))
	copy(p.history[:], samples[len(samples)-len(p.history):])
}

func (p *truePeak) finish(coefficients *peakFIR) float64 {
	var padded [2 * (peakTaps - 1)]float64
	p.add(padded[:], coefficients)
	return p.peak
}
