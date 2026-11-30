package heaac

import "math"

// process combines the low-band analysis and reconstructed high band, with
// a six-slot allowance for variable envelope borders. See 4.6.18.5 and
// Cor.1:2004 in ISO/IEC 14496-3:2001/Amd.1:2003.
func (e *sbrElement) process(
	out *[sbrSlots][64]complex128, ch int, in []float64, haveData bool,
) {
	c := &e.ch[ch]
	c.analysis(in)

	currentStart, currentEnd := 32, 32
	leading, trailing := 0, 0
	if e.tablesOK {
		currentStart = e.kx
		currentEnd = e.kx + e.m
		leading = c.previousTail
	}
	if e.tablesOK && haveData {
		leading = min(leading, sbrRate*c.tE[0])
		trailing = max(0, sbrRate*c.tE[c.numEnv]-sbrSlots)
		e.dequant(ch)
		e.hfGenerate(c)
		e.hfAdjust(c)
	} else {
		clear(c.yBuf[:])
	}

	for slot := range out {
		lo, hi := currentStart, currentEnd
		hf := &c.yBuf[slot+sbrHFAdj]
		if slot < leading {
			lo, hi = c.previousStart, c.previousEnd
			hf = &c.yTail[slot]
		}
		copy(out[slot][:lo], c.xLow[slot+sbrHFAdj][:lo])
		copy(out[slot][lo:hi], hf[lo:hi])
		clear(out[slot][hi:])
	}
	// Only the slots beyond the frame can overlap the next one.
	copy(c.yTail[:trailing], c.yBuf[sbrSlots+sbrHFAdj:])
	c.previousStart, c.previousEnd, c.previousTail = currentStart, currentEnd, trailing
}

// ahead provides the five low analysis bands needed by the PS hybrid
// filters for their six-slot lookahead.
func (c *sbrChannel) ahead() *[6][5]complex128 {
	var out [6][5]complex128
	for i := range out {
		copy(out[i][:], c.xLow[sbrSlots+sbrHFAdj+i][:])
	}
	return &out
}

type sbrAdjustment struct {
	want, measured    [64]float64
	gain, noise, tone [64]float64
}

func (e *sbrElement) hfAdjust(c *sbrChannel) {
	for env := range c.numEnv {
		begin := sbrHFAdj + sbrRate*c.tE[env]
		end := sbrHFAdj + sbrRate*c.tE[env+1]
		var tonal [64]bool
		for i := range e.nHigh {
			k := (e.fHigh[i] + e.fHigh[i+1]) / 2
			tonal[k] = c.addHarmonic[i] != 0 && (env >= c.lA || c.previousTones[k])
		}
		lastEnvelope := env == c.numEnv-1
		if lastEnvelope {
			c.previousTones = tonal
		}
		var adjustment sbrAdjustment
		noNoise := env == c.lA || env == 0 && c.lAPrevIsEnd
		e.makeAdjustment(c, &adjustment, &tonal, env, begin, end, noNoise)
		for band := 0; band+1 < len(e.fLim); band++ {
			adjustment.limit(e.kx+e.fLim[band], e.kx+e.fLim[band+1], e.hdr.limiterGains, noNoise)
		}
		c.renderAdjustment(&adjustment, e.kx, e.kx+e.m, begin, end, noNoise, e.hdr.smooth == 0)
	}
	c.lAPrevIsEnd = c.lA == c.numEnv
}

func (e *sbrElement) makeAdjustment(
	c *sbrChannel,
	a *sbrAdjustment,
	tonal *[64]bool,
	env, begin, end int,
	noNoise bool,
) {
	noiseEnv := 0
	if c.numNoise > 1 && c.tE[env] >= c.tQ[1] {
		noiseEnv = 1
	}
	var q [64]float64
	for j := range e.nQ {
		for k := e.fNoise[j]; k < e.fNoise[j+1]; k++ {
			q[k] = c.qOrig[noiseEnv][j]
		}
	}

	edges := e.bandEdges(c.freqRes[env])
	for j := 0; j+1 < len(edges); j++ {
		lo, hi := edges[j], edges[j+1]
		target := c.eOrig[env][j]
		hasTone := false
		var sum float64
		for k := lo; k < hi; k++ {
			for slot := begin; slot < end; slot++ {
				a.measured[k] += sbrMagnitudeSquared(c.yBuf[slot][k])
			}
			a.measured[k] /= float64(end - begin)
			sum += a.measured[k]
			hasTone = hasTone || tonal[k]
		}
		for k := lo; k < hi; k++ {
			if e.hdr.interpolFreq == 0 {
				a.measured[k] = sum / float64(hi-lo)
			}
			a.want[k] = target
			a.noise[k] = math.Sqrt(target * q[k] / (1 + q[k]))
			if tonal[k] {
				a.tone[k] = math.Sqrt(target / (1 + q[k]))
			}
			gain := target / (1 + a.measured[k]) // epsilon = 1 per Cor.1:2004.
			switch {
			case hasTone:
				gain *= q[k] / (1 + q[k])
			case !noNoise:
				gain /= 1 + q[k]
			}
			a.gain[k] = math.Sqrt(gain)
		}
	}
}

func sbrMagnitudeSquared(v complex128) float64 {
	return real(v)*real(v) + imag(v)*imag(v)
}

// limit applies the maximum gain and recovers lost energy within each
// limiter band, as specified by 4.6.18.7.5 and its corrigendum.
func (a *sbrAdjustment) limit(lo, hi, limiter int, noNoise bool) {
	const epsilon = 1e-12
	wanted, current := epsilon, epsilon
	for k := lo; k < hi; k++ {
		wanted += a.want[k]
		current += a.measured[k]
	}
	ratio := [...]float64{0.70795, 1, 1.41254, 1e10}[limiter]
	maxGain := min(1e5, math.Sqrt(wanted/current)*ratio)
	energy := epsilon
	for k := lo; k < hi; k++ {
		if a.gain[k] > maxGain {
			a.noise[k] *= maxGain / a.gain[k]
			a.gain[k] = maxGain
		}
		energy += a.measured[k]*a.gain[k]*a.gain[k] + a.tone[k]*a.tone[k]
		if a.tone[k] == 0 && !noNoise {
			energy += a.noise[k] * a.noise[k]
		}
	}
	const maxBoost = 1.584893192
	boost := min(maxBoost, math.Sqrt(wanted/energy))
	for k := lo; k < hi; k++ {
		a.gain[k] *= boost
		a.noise[k] *= boost
		a.tone[k] *= boost
	}
}

// 4.6.18.7.6 uses the same five tap smoothing filter for noise and gain.
var sbrSmooth = [...]float64{
	0.33333333333333,
	0.30150283239582,
	0.21816949906249,
	0.11516383427084,
	0.03183050093751,
}

func (c *sbrChannel) renderAdjustment(
	a *sbrAdjustment,
	lo, hi, begin, end int,
	noNoise, smoothing bool,
) {
	if c.smoothReset {
		for i := range c.gTemp {
			c.gTemp[i], c.qTemp[i] = a.gain, a.noise
		}
		c.smoothReset = false
		c.indexNoise = 0
	}
	for i := begin; i < end; i++ {
		phase := [...]complex128{1, 1i, -1, -1i}[c.indexSine]
		for k := lo; k < hi; k++ {
			gain, noise := a.gain[k], a.noise[k]
			if smoothing && !noNoise {
				gain, noise = gain*sbrSmooth[0], noise*sbrSmooth[0]
				for j, weight := range sbrSmooth[1:] {
					at := (c.smoothIndex - 1 - j) & 3
					gain += weight * c.gTemp[at][k]
					noise += weight * c.qTemp[at][k]
				}
			}
			v := c.yBuf[i][k] * complex(gain, 0)
			c.indexNoise = (c.indexNoise + 1) & 511
			switch {
			case a.tone[k] != 0:
				s := phase
				if k&1 != 0 {
					s = complex(real(phase), -imag(phase))
				}
				v += complex(a.tone[k], 0) * s
			case !noNoise:
				n := sbrNoise[c.indexNoise]
				v += complex(noise*n[0], noise*n[1])
			}
			c.yBuf[i][k] = v
		}
		c.gTemp[c.smoothIndex], c.qTemp[c.smoothIndex] = a.gain, a.noise
		c.smoothIndex = (c.smoothIndex + 1) & 3
		c.indexSine = (c.indexSine + 1) & 3
	}
}
