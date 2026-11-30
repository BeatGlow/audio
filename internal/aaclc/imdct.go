package aaclc

import (
	"math"
	"math/bits"
	"math/cmplx"
)

// mdct implements the lapped cosine transform through the odd-frequency
// bins of a length-4N Fourier transform. The same transform and phase
// rotation implement both directions of the cosine transform.
type mdct struct {
	size    int
	buffer  []complex128
	twiddle []complex128
	phase   []complex128
	order   []int
}

func newMDCT(size int) *mdct {
	length := 4 * size
	m := &mdct{
		size:    size,
		buffer:  make([]complex128, length),
		twiddle: make([]complex128, length/2),
		phase:   make([]complex128, size),
		order:   make([]int, length),
	}
	angle := 2 * math.Pi / float64(length)
	for i := range m.twiddle {
		m.twiddle[i] = cmplx.Rect(1, -angle*float64(i))
	}
	for i := range m.phase {
		m.phase[i] = cmplx.Rect(1, -angle*(float64(size)/2+0.5)*float64(2*i+1))
	}
	shift := bits.UintSize - bits.Len(uint(length-1))
	for i := range m.order {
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

func (m *mdct) forward(dst, pcm []float64) {
	clear(m.buffer)
	for i, sample := range pcm {
		m.buffer[m.order[i]] = complex(sample, 0)
	}
	m.transform()
	for i, phase := range m.phase {
		dst[i] = real(m.buffer[2*i+1] * phase)
	}
}

func (m *mdct) inverse(dst, spectrum []float64) {
	clear(m.buffer)
	for i, coefficient := range spectrum {
		m.buffer[m.order[2*i+1]] = complex(coefficient, 0) * m.phase[i]
	}
	m.transform()
	normalization := 1 / float64(m.size)
	for i := range dst {
		dst[i] = real(m.buffer[i]) * normalization
	}
}
