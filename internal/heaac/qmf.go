package heaac

import (
	"math"
	"math/bits"
	"math/cmplx"
)

// ISO/IEC 14496-3:2001/Amd.1:2003, 4.6.18.4 specifies the complex QMF
// modulation matrices and their shared prototype window (Table 4.A.87).
// Expanding each matrix exponent leaves an inverse FFT between two phase
// rotations. This replaces the per-slot matrix products with 64- or
// 128-point transforms. The phase tables include the modulation scale.
var qmfPhases = makeQMFPhases()

type qmfModulation struct {
	roots     [64]complex128
	halfBin   [128]complex128
	analysis  [32]complex128
	synthesis [64]complex128
}

func makeQMFPhases() (p qmfModulation) {
	for i := range p.roots {
		p.roots[i] = cmplx.Rect(1, 2*math.Pi*float64(i)/128)
	}
	for i := range p.halfBin {
		p.halfBin[i] = cmplx.Rect(1, math.Pi*float64(i)/128)
	}
	for k := range p.analysis {
		p.analysis[k] = cmplx.Rect(2, -math.Pi*(float64(k)+0.5)/128)
	}
	for k := range p.synthesis {
		// Cor.1:2004 aligns the 32-band phase with every other
		// full-rate sample.
		p.synthesis[k] = cmplx.Rect(1.0/64, -255*math.Pi*(float64(k)+0.5)/128)
	}
	return p
}

// inverseQMFTransform takes bit-reversed input and returns unscaled,
// ordered output. Both transform lengths share the 128-point roots.
func inverseQMFTransform(buf []complex128) {
	for width := 2; width <= len(buf); width *= 2 {
		half, step := width/2, 128/width
		for start := 0; start < len(buf); start += width {
			lower := buf[start : start+half]
			upper := buf[start+half : start+width]
			for i, value := range upper {
				v := value * qmfPhases.roots[i*step]
				u := lower[i]
				lower[i], upper[i] = u+v, u-v
			}
		}
	}
}

func (c *sbrChannel) analysis(in []float64) {
	// Keep the low-band samples that will overlap the next frame.
	copy(c.xLow[:sbrHFGen], c.xLow[sbrSlots:])
	for slot := range sbrSlots {
		copy(c.anaX[32:], c.anaX[:])
		for sample := range 32 {
			c.anaX[sample] = in[32*slot+31-sample]
		}

		var modulated [64]complex128
		for i := range modulated {
			var folded float64
			for phase := range 5 {
				sample := i + 64*phase
				folded += c.anaX[sample] * sbrQMFWindow[2*sample]
			}
			modulated[bits.Reverse8(uint8(i))>>2] = complex(folded, 0) * qmfPhases.halfBin[2*i]
		}
		inverseQMFTransform(modulated[:])
		for band, phase := range qmfPhases.analysis {
			c.xLow[sbrHFGen+slot][band] = modulated[band] * phase
		}
	}
}

func (c *sbrChannel) synthesis(x *[sbrSlots][64]complex128, out []float64) {
	synthesizeQMF(x, out, c.synV[:], 64)
}

func (c *sbrChannel) synthesis32(x *[sbrSlots][64]complex128, out []float64) {
	synthesizeQMF(x, out, c.synV32[:], 32)
}

func synthesizeQMF(input *[sbrSlots][64]complex128, output, delay []float64, bands int) {
	points := 2 * bands
	stride := 64 / bands
	shift := 8 - bits.Len(uint(points-1))
	for slot := range input {
		copy(delay[points:], delay)
		var modulated [128]complex128
		for k, subband := range input[slot][:bands] {
			modulated[bits.Reverse8(uint8(k))>>shift] = subband * qmfPhases.synthesis[k]
		}
		inverseQMFTransform(modulated[:points])
		for sample, value := range modulated[:points] {
			delay[sample] = real(value * qmfPhases.halfBin[sample*stride])
		}

		// The filter selects the first half of each even block and the
		// second half of each odd block from its ten most recent blocks.
		for i := range bands {
			var sum float64
			for block := range 10 {
				v := (2*block+block%2)*bands + i
				w := stride * (block*bands + i)
				sum += delay[v] * sbrQMFWindow[w]
			}
			output[slot*bands+i] = sum
		}
	}
}
