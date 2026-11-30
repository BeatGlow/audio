package heaac

import (
	"math"
	"math/bits"
	"math/cmplx"
)

// ISO/IEC 14496-3:2001/Amd.1:2003, 4.6.18.4 specifies the complex QMF
// modulation matrices and their shared prototype window (Table 4.A.87).
// Expanding each matrix exponent leaves an inverse FFT between two phase
// rotations. This replaces the per-slot matrix products with 32- or
// 64-point transforms. The phase tables include the modulation scale.
var qmfPhases = makeQMFPhases()

type qmfModulation struct {
	roots     [64]complex128
	halfBin   [128]complex128
	analysis  [32]complex128
	synthesis [64]complex128
}

func makeQMFPhases() (p qmfModulation) {
	for i := range p.roots {
		p.roots[i] = cmplx.Rect(1, 2*math.Pi*float64(i)/64)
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
// ordered output. Both lengths share the 64-point roots.
func inverseQMFTransform(buf []complex128) {
	width := 4
	if len(buf) == 32 {
		// Five radix-2 stages require one extra initial butterfly.
		for i := 0; i < len(buf); i += 2 {
			even, odd := buf[i], buf[i+1]
			buf[i], buf[i+1] = even+odd, even-odd
		}
		width = 8
	}

	// Fuse two radix-2 stages. Rotating the last difference by a
	// quarter turn leaves three complex products per butterfly.
	for ; width <= len(buf); width *= 4 {
		quarter, step := width/4, 64/width
		for start := 0; start < len(buf); start += width {
			first := buf[start : start+quarter]
			second := buf[start+quarter : start+2*quarter]
			third := buf[start+2*quarter : start+3*quarter]
			fourth := buf[start+3*quarter : start+width]
			for i, a := range first {
				phase := i * step
				b := second[i] * qmfPhases.roots[2*phase]
				c := third[i] * qmfPhases.roots[phase]
				d := fourth[i] * qmfPhases.roots[3*phase]
				even, odd := a+b, a-b
				sum, difference := c+d, c-d
				rotated := complex(-imag(difference), real(difference))
				first[i], third[i] = even+sum, even-sum
				second[i], fourth[i] = odd+rotated, odd-rotated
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

const qmfHistoryBlocks = 10

func synthesizeQMF(input *[sbrSlots][64]complex128, output []float32, delay []float64, bands, head int) int {
	points := 2 * bands
	stride := 64 / bands
	shift := 8 - bits.Len(uint(bands-1))
	for slot := range input {
		// Move the history cursor and overwrite the oldest slot.
		if head == 0 {
			head = qmfHistoryBlocks
		}
		head--
		latest := delay[head*points : (head+1)*points]
		// Treat synthesis as a cosine transform of the real parts
		// and a sine transform of the imaginary parts. Negating the
		// odd imaginary parts maps the sine basis onto the cosine
		// basis at the reflected output index. With even inputs in
		// order and odd inputs reversed, one FFT computes both halves.
		var modulated [64]complex128
		for i := range bands / 2 {
			even, odd := 2*i, 2*i+1
			at := int(bits.Reverse8(uint8(i)) >> shift)
			modulated[at] = input[slot][even] * qmfPhases.synthesis[even]
			modulated[bands-1-at] = cmplx.Conj(input[slot][odd] * qmfPhases.synthesis[odd])
		}
		inverseQMFTransform(modulated[:bands])
		for sample, value := range modulated[:bands] {
			v := value * qmfPhases.halfBin[sample*stride]
			latest[sample], latest[bands+sample] = real(v), -imag(v)
		}

		// The filter selects the first half of each even block and the
		// second half of each odd block from its ten most recent blocks.
		var positions [qmfHistoryBlocks]int
		for block := range positions {
			positions[block] = (2*((head+block)%qmfHistoryBlocks) + block%2) * bands
		}
		for i := range bands {
			var sum float64
			for block, tap := range positions {
				w := stride * (block*bands + i)
				sum += delay[tap+i] * sbrQMFWindow[w]
			}
			output[slot*bands+i] = float32(sum / 32768)
		}
	}
	return head
}
