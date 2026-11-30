package wma

import (
	"math"
	"slices"
)

type voiceQuantizer struct {
	width         int
	scale, offset float64
}

var (
	voiceIndependent10 = [...]voiceQuantizer{
		{8, 5.2187144800e-3, -2.15522e-1}, {6, 1.4626986422e-3, -6.1646e-2},
		{5, 9.6179549166e-4, -3.3486e-2}, {5, 1.1325736225e-3, -5.7408e-2},
	}
	voiceIndependent16 = [...]voiceQuantizer{
		{8, 3.3439586280e-3, -1.27576e-1}, {6, 6.9908173703e-4, -2.4292e-2},
		{7, 3.3216608306e-3, -1.28094e-1}, {6, 1.0334960326e-3, -3.2128e-2},
		{7, 3.1899104283e-3, -1.29816e-1},
	}
	voiceResidual10 = [...]voiceQuantizer{
		{7, 2.5807601174e-3, -1.07448e-1}, {6, 1.2354460219e-3, -5.2706e-2},
		{6, 1.1763821673e-3, -5.1634e-2},
	}
	voiceResidual16 = [...]voiceQuantizer{
		{7, 1.2232979501e-3, -5.5830e-2}, {7, 1.4062241527e-3, -5.2908e-2},
		{7, 1.6114744851e-3, -5.4776e-2},
	}
)

func readVoiceLSF(r *bitReader, out []float64, book []uint8, stages []voiceQuantizer) {
	for _, stage := range stages {
		start := len(out) * r.read(stage.width)
		for k, q := range book[start : start+len(out)] {
			out[k] += math.Pi*stage.offset + stage.scale*float64(q)
		}
		book = book[len(out)<<stage.width:]
	}
}

func (d *Voice) readIndependentLSF(r *bitReader, out []float64) {
	if d.order == 10 {
		readVoiceLSF(r, out, voiceLSP10i[:], voiceIndependent10[:])
		return
	}
	readVoiceLSF(r, out[:5], voiceLSP16i1[:], voiceIndependent16[:2])
	readVoiceLSF(r, out[5:10], voiceLSP16i2[:], voiceIndependent16[2:4])
	readVoiceLSF(r, out[10:], voiceLSP16i3[:], voiceIndependent16[4:])
}

func (d *Voice) readResidualLSF(r *bitReader, sets *[3][16]float64) {
	d.readIndependentLSF(r, sets[2][:d.order])
	index := r.read(5)
	var residual [32]float64
	if d.order == 10 {
		readVoiceLSF(r, residual[:20], voiceLSP10r[:], voiceResidual10[:])
	} else {
		readVoiceLSF(r, residual[:10], voiceLSP16r1[:], voiceResidual16[:1])
		readVoiceLSF(r, residual[10:20], voiceLSP16r2[:], voiceResidual16[1:2])
		readVoiceLSF(r, residual[20:], voiceLSP16r3[:], voiceResidual16[2:])
	}
	weights := d.interp[2*d.order*index:]
	for i, mean := range d.mean {
		current := sets[2][i]
		delta := d.lsf[i] - mean - current
		sets[0][i] = mean + current + float64(weights[i])*delta - residual[2*i]
		sets[1][i] = mean + current + float64(weights[d.order+i])*delta - residual[2*i+1]
		sets[2][i] = mean + current
	}
}

func stabilizeVoiceLSF(lsf []float64) {
	lsf[0] = max(lsf[0], 0.0015*math.Pi)
	for i := 1; i < len(lsf); i++ {
		lsf[i] = max(lsf[i], lsf[i-1]+0.0125*math.Pi)
	}
	last := len(lsf) - 1
	lsf[last] = min(lsf[last], 0.9985*math.Pi)
	if lsf[last] < lsf[last-1] {
		slices.Sort(lsf)
	}
}

func voicePolynomial(lsps []float64, poly []float64) {
	poly[0] = 1
	poly[1] = -2 * lsps[0]
	for i := 2; i < len(poly); i++ {
		a := -2 * lsps[2*i-2]
		poly[i] = a*poly[i-1] + 2*poly[i-2]
		for j := i - 1; j >= 2; j-- {
			poly[j] += a*poly[j-1] + poly[j-2]
		}
		poly[1] += a
	}
}

func voiceLPC(out []float32, previous, current []float64, weight float64) {
	var cosine [16]float64
	for i, v := range current {
		cosine[i] = math.Cos(previous[i] + weight*(v-previous[i]))
	}
	half := len(current) / 2
	var p, q [9]float64
	voicePolynomial(cosine[:], p[:half+1])
	voicePolynomial(cosine[1:], q[:half+1])
	for i := range half {
		a, b := p[i+1]+p[i], q[i+1]-q[i]
		out[i], out[2*half-1-i] = float32(0.5*(a+b)), float32(0.5*(a-b))
	}
}

func voiceSynthesize(buffer []float32, start int, excitation, lpc []float32) {
	for i, sample := range excitation {
		at := start + i
		for j, coefficient := range lpc {
			sample -= coefficient * buffer[at-j-1]
		}
		buffer[at] = sample
	}
}
