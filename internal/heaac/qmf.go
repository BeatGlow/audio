package heaac

import "math"

// ISO/IEC 14496-3:2001/Amd.1:2003, 4.6.18.4 specifies the complex QMF
// modulation matrices and their shared prototype window (Table 4.A.87).
var (
	analysisQMF = analysisModulation()
	fullQMF     = synthesisModulation(64)
	halfQMF     = synthesisModulation(32)
)

func analysisModulation() (weights [32][64]complex128) {
	for band := range weights {
		for sample := range weights[band] {
			angle := math.Pi / 64 * (float64(band) + 0.5) * (2*float64(sample) - 0.5)
			s, c := math.Sincos(angle)
			weights[band][sample] = complex(2*c, 2*s)
		}
	}
	return weights
}

func synthesisModulation(bands int) [128][64]complex128 {
	var weights [128][64]complex128
	step := float64(64 / bands)
	for sample := range 2 * bands {
		// Use the full-rate phase at every other sample for 32 bands.
		// Cor.1:2004 corrects the half-rate phase from 127 to 127.5.
		angle := math.Pi / 128 * (2*step*float64(sample) - 255)
		for band := range bands {
			s, c := math.Sincos(angle * (float64(band) + 0.5))
			weights[sample][band] = complex(c/64, s/64)
		}
	}
	return weights
}

func (c *sbrChannel) analysis(in []float64) {
	// Keep the low-band samples that will overlap the next frame.
	copy(c.xLow[:sbrHFGen], c.xLow[sbrSlots:])
	for slot := range sbrSlots {
		copy(c.anaX[32:], c.anaX[:])
		for sample := range 32 {
			c.anaX[sample] = in[32*slot+31-sample]
		}

		var folded [64]float64
		for i := range folded {
			for phase := range 5 {
				sample := i + 64*phase
				folded[i] += c.anaX[sample] * sbrQMFWindow[2*sample]
			}
		}
		for band := range &analysisQMF {
			var subband complex128
			for sample, weight := range &analysisQMF[band] {
				subband += complex(folded[sample], 0) * weight
			}
			c.xLow[sbrHFGen+slot][band] = subband
		}
	}
}

func (c *sbrChannel) synthesis(x *[sbrSlots][64]complex128, out []float64) {
	synthesizeQMF(x, out, c.synV[:], &fullQMF, 64)
}

func (c *sbrChannel) synthesis32(x *[sbrSlots][64]complex128, out []float64) {
	synthesizeQMF(x, out, c.synV32[:], &halfQMF, 32)
}

func synthesizeQMF(
	input *[sbrSlots][64]complex128,
	output, delay []float64,
	weights *[128][64]complex128,
	bands int,
) {
	stride := 64 / bands
	for slot, subbands := range input {
		copy(delay[2*bands:], delay)
		for sample := range 2 * bands {
			var sum float64
			for k := range bands {
				sum += real(subbands[k] * weights[sample][k])
			}
			delay[sample] = sum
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
