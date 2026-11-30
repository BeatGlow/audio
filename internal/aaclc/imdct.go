package aaclc

import (
	"math"
	"math/bits"
	"math/cmplx"
)

// mdct folds a 2N-sample block into an N-point DCT-IV. A radix-2 FFT
// of length N/2 computes the DCT-IV for both transform directions.
type mdct struct {
	folded  []float64
	buffer  []complex128
	twiddle []complex128
	phase   []complex128
	order   []int
}

func newMDCT(size int) *mdct {
	length := size / 2
	m := &mdct{
		folded:  make([]float64, size),
		buffer:  make([]complex128, length),
		twiddle: make([]complex128, length/2),
		phase:   make([]complex128, length),
		order:   make([]int, length),
	}
	for i := range m.twiddle {
		m.twiddle[i] = cmplx.Rect(1, -2*math.Pi*float64(i)/float64(length))
	}
	shift := bits.UintSize - bits.Len(uint(length-1))
	for i := range m.phase {
		// Split the half-bin phase correction between input and output.
		m.phase[i] = cmplx.Rect(1, -math.Pi*(float64(i)+0.125)/float64(size))
		m.order[i] = int(bits.Reverse(uint(i)) >> shift)
	}
	return m
}

func (m *mdct) transform() {
	for span := 2; span <= len(m.buffer); span *= 2 {
		half := span / 2
		stride := len(m.buffer) / span
		for base := 0; base < len(m.buffer); base += span {
			for j := range half {
				a, b := base+j, base+j+half
				product := m.twiddle[j*stride] * m.buffer[b]
				m.buffer[a], m.buffer[b] = m.buffer[a]+product, m.buffer[a]-product
			}
		}
	}
}

// Pairing each even input with the corresponding odd input from the
// opposite end yields two DCT-IV coefficients per complex FFT bin.
func (m *mdct) dctIV(dst, src []float64) {
	last := len(src) - 1
	for i, phase := range m.phase {
		m.buffer[m.order[i]] = complex(src[2*i], src[last-2*i]) * phase
	}
	m.transform()
	for i, phase := range m.phase {
		value := m.buffer[i] * phase
		dst[2*i], dst[last-2*i] = real(value), -imag(value)
	}
}

func (m *mdct) forward(dst, pcm []float64) {
	half := len(m.folded) / 2
	// Reflect and sign the shifted cosine basis back into the DCT-IV
	// interval. The inverse uses the transpose of this folding step.
	for i := range half {
		m.folded[i] = -pcm[3*half+i] - pcm[3*half-1-i]
		m.folded[half+i] = pcm[i] - pcm[2*half-1-i]
	}
	m.dctIV(dst, m.folded)
}

func (m *mdct) inverse(dst, spectrum []float64) {
	m.dctIV(m.folded, spectrum)
	half := len(m.folded) / 2
	scale := 1 / float64(len(m.folded))
	for i := range half {
		dst[i] = m.folded[half+i] * scale
		dst[half+i] = -m.folded[2*half-1-i] * scale
		dst[2*half+i] = -m.folded[half-1-i] * scale
		dst[3*half+i] = -m.folded[i] * scale
	}
}
