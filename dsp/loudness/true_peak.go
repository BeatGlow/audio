package loudness

import "math"

// Four phases of the 12-tap interpolator in ITU-R BS.1770-5 Annex 2.
var peakCoefficients = [4][12]float64{
	{0.0017089843750, 0.0109863281250, -0.0196533203125, 0.0332031250000,
		-0.0594482421875, 0.1373291015625, 0.9721679687500, -0.1022949218750,
		0.0476074218750, -0.0266113281250, 0.0148925781250, -0.0083007812500},
	{-0.0291748046875, 0.0292968750000, -0.0517578125000, 0.0891113281250,
		-0.1665039062500, 0.4650878906250, 0.7797851562500, -0.2003173828125,
		0.1015625000000, -0.0582275390625, 0.0330810546875, -0.0189208984375},
	{-0.0189208984375, 0.0330810546875, -0.0582275390625, 0.1015625000000,
		-0.2003173828125, 0.7797851562500, 0.4650878906250, -0.1665039062500,
		0.0891113281250, -0.0517578125000, 0.0292968750000, -0.0291748046875},
	{-0.0083007812500, 0.0148925781250, -0.0266113281250, 0.0476074218750,
		-0.1022949218750, 0.9721679687500, 0.1373291015625, -0.0594482421875,
		0.0332031250000, -0.0196533203125, 0.0109863281250, 0.0017089843750},
}

type truePeak struct {
	history [24]float64
	next    int
	peak    float64
}

func (p *truePeak) add(sample float64) {
	// Mirroring the history keeps the active convolution span contiguous.
	const taps = len(peakCoefficients[0])
	p.history[p.next] = sample
	p.history[p.next+taps] = sample
	p.next++
	if p.next == taps {
		p.next = 0
	}
	history := p.history[p.next : p.next+taps]
	p.peak = max(p.peak, math.Abs(sample))
	for _, phase := range &peakCoefficients {
		var interpolated float64
		for i, weight := range &phase {
			interpolated += weight * history[i]
		}
		p.peak = max(p.peak, math.Abs(interpolated))
	}
}

func (p *truePeak) finish() float64 {
	for range len(peakCoefficients[0]) - 1 {
		p.add(0)
	}
	return p.peak
}
