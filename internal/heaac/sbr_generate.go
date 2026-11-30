package heaac

import (
	"math"
	"math/cmplx"
)

// dequant converts the SBR scalefactors to the original envelope energy and
// noise-to-signal ratios. ISO/IEC 14496-3:2001/Amd.1:2003, 4.6.18.3.5.
func (e *sbrElement) dequant(ch int) {
	c := &e.ch[ch]
	power, pan := 1.0, 12
	if c.ampRes == 0 {
		power, pan = 0.5, 24
	}
	for i := range c.numEnv {
		for band := range e.numBands(c.freqRes[i]) {
			level := c.env[i][band]
			balance := 1.0
			if e.coupling {
				level = e.ch[0].env[i][band]
				balance = splitSBREnergy(power*float64(e.ch[1].env[i][band]-pan), ch)
			}
			c.eOrig[i][band] = 64 * math.Exp2(power*float64(level)) * balance
		}
	}
	for i := range c.numNoise {
		for band := range e.nQ {
			level := c.noise[i][band]
			balance := 1.0
			if e.coupling {
				level = e.ch[0].noise[i][band]
				balance = splitSBREnergy(float64(e.ch[1].noise[i][band]-12), ch)
			}
			c.qOrig[i][band] = math.Exp2(float64(6-level)) * balance
		}
	}
}

func splitSBREnergy(balance float64, ch int) float64 {
	if ch == 0 {
		balance = -balance
	}
	return 2 / (1 + math.Exp2(balance))
}

// The current and previous inverse-filter modes select the chirp in
// ISO/IEC 14496-3:2001/Amd.1:2003, Table 4.118.
var sbrChirp = [4][4]float64{
	{0, 0.60, 0.90, 0.98},
	{0.60, 0.75, 0.90, 0.98},
	{0, 0.75, 0.90, 0.98},
	{0, 0.75, 0.90, 0.98},
}

func (c *sbrChannel) updateChirp(bands int) {
	for band := range bands {
		prior := c.bwPrev[band]
		target := sbrChirp[c.invfPrev[band]][c.invf[band]]
		weight := 0.90625
		if target < prior {
			weight = 0.75
		}
		next := target*weight + prior*(1-weight)
		if next < 0.015625 {
			next = 0
		}
		c.bwPrev[band] = next
	}
	clear(c.bwPrev[bands:])
	c.invfPrev = c.invf
}

// predictSBR estimates a two-tap complex predictor using the covariance
// method in 4.6.18.6.2. The terms use the same time interval for both lags.
func (c *sbrChannel) predictSBR(band int) (a0, a1 complex128) {
	var power1, power2 float64
	var cross01, cross02, cross12 complex128
	for i := sbrHFAdj; i < len(c.xLow); i++ {
		x, y, z := c.xLow[i][band], c.xLow[i-1][band], c.xLow[i-2][band]
		cy, cz := cmplx.Conj(y), cmplx.Conj(z)
		power1 += real(y * cy)
		power2 += real(z * cz)
		cross01 += x * cy
		cross02 += x * cz
		cross12 += y * cz
	}
	if power1 == 0 {
		return 0, 0
	}
	const relaxation = 1e-6
	determinant := power1*power2 - real(cross12*cmplx.Conj(cross12))/(1+relaxation)
	if determinant != 0 {
		a1 = (cross01*cross12 - complex(power1, 0)*cross02) / complex(determinant, 0)
	}
	a0 = -(cross01 + a1*cmplx.Conj(cross12)) / complex(power1, 0)
	if cmplx.Abs(a0) >= 4 || cmplx.Abs(a1) >= 4 {
		return 0, 0
	}
	return a0, a1
}

// hfGenerate patches low subbands into the high band and applies inverse
// filtering over the coded envelope times (4.6.18.6.3).
func (e *sbrElement) hfGenerate(c *sbrChannel) {
	c.updateChirp(e.nQ)
	var first, second [32]complex128
	for k := range e.k0 {
		first[k], second[k] = c.predictSBR(k)
	}
	clear(c.yBuf[:])
	begin := sbrHFAdj + sbrRate*c.tE[0]
	end := sbrHFAdj + sbrRate*c.tE[c.numEnv]
	target, noise := e.kx, 0
	for i, width := range e.patchNum {
		for k := range width {
			source := e.patchSrc[i] + k
			for noise+1 < e.nQ && target >= e.fNoise[noise+1] {
				noise++
			}
			bw := c.bwPrev[noise]
			a0 := first[source] * complex(bw, 0)
			a1 := second[source] * complex(bw*bw, 0)
			for slot := begin; slot < end; slot++ {
				c.yBuf[slot][target] = c.xLow[slot][source] +
					a0*c.xLow[slot-1][source] + a1*c.xLow[slot-2][source]
			}
			target++
		}
	}
}
