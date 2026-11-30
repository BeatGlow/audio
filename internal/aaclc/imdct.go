package aaclc

import (
	"math"
	"math/bits"
	"math/cmplx"
)

// mdct folds a 2N-sample block into an N-point DCT-IV. An FFT
// of length N/2 computes the DCT-IV for both transform directions.
type mdct struct {
	*mdctTables
	folded []float64
	buffer []complex128
}

// The transform tables depend only on block size. Each encoder or decoder
// keeps its own scratch space and shares these read-only tables.
type mdctTables struct {
	twiddle []complex128
	phase   []complex128
	order   []int
}

var (
	longMDCTTables  = makeMDCTTables(SamplesPerFrame)
	shortMDCTTables = makeMDCTTables(shortFrame)
)

func newMDCT(size int) *mdct {
	var tables *mdctTables
	switch size {
	case SamplesPerFrame:
		tables = longMDCTTables
	case shortFrame:
		tables = shortMDCTTables
	default:
		tables = makeMDCTTables(size)
	}
	return &mdct{
		mdctTables: tables,
		folded:     make([]float64, size),
		buffer:     make([]complex128, size/2),
	}
}

func makeMDCTTables(size int) *mdctTables {
	length := size / 2
	tables := &mdctTables{
		twiddle: make([]complex128, 3*length/4),
		phase:   make([]complex128, length),
		order:   make([]int, length),
	}
	for i := range tables.twiddle {
		tables.twiddle[i] = cmplx.Rect(1, -2*math.Pi*float64(i)/float64(length))
	}
	shift := bits.UintSize - bits.Len(uint(length-1))
	for i := range tables.phase {
		// Split the half-bin phase correction between input and output.
		tables.phase[i] = cmplx.Rect(1, -math.Pi*(float64(i)+0.125)/float64(size))
		tables.order[i] = int(bits.Reverse(uint(i)) >> shift)
	}
	return tables
}

func (m *mdct) transform() {
	buffer, twiddle := m.buffer, m.twiddle
	length := len(buffer)
	span := 4
	if length >= span {
		// In the first four-point stage all twiddles equal one.
		for base := 0; base < length; base += 4 {
			x := (*[4]complex128)(buffer[base:])
			x[0], x[1], x[2], x[3] = fft4(x[0], x[1], x[2], x[3])
		}
		span *= 4
	}
	for ; span <= length; span *= 4 {
		quarter := span / 4
		stride := length / span
		for base := 0; base < length; base += span {
			group := buffer[base : base+span]
			first := group[:quarter]
			second := group[quarter : 2*quarter]
			third := group[2*quarter : 3*quarter]
			fourth := group[3*quarter:]
			for j, a := range first {
				// Fuse two radix-2 stages. The bit-reversed input
				// order places the 2j twiddle before the j twiddle.
				step := j * stride
				b := second[j] * twiddle[2*step]
				c := third[j] * twiddle[step]
				d := fourth[j] * twiddle[3*step]
				first[j], second[j], third[j], fourth[j] = fft4(a, b, c, d)
			}
		}
	}
	// A power of two with an odd exponent has one radix-2 stage left.
	if span/2 == length {
		half := length / 2
		first, second := buffer[:half], buffer[half:]
		for i, a := range first {
			b := twiddle[i] * second[i]
			first[i], second[i] = a+b, a-b
		}
	}
}

func fft4(a, b, c, d complex128) (complex128, complex128, complex128, complex128) {
	even, odd := a+b, a-b
	sum, diff := c+d, c-d
	rotated := complex(imag(diff), -real(diff))
	return even + sum, odd + rotated, even - sum, odd - rotated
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

// inverseFolded returns the N independent samples of the inverse
// transform. The full 2N samples follow by reflection and sign changes.
func (m *mdct) inverseFolded(spectrum []float64) []float64 {
	m.dctIV(m.folded, spectrum)
	return m.folded
}

func (m *mdct) inverse(dst, spectrum []float64) {
	folded := m.inverseFolded(spectrum)
	half := len(folded) / 2
	scale := 1 / float64(len(folded))
	for i := range half {
		dst[i] = folded[half+i] * scale
		dst[half+i] = -folded[2*half-1-i] * scale
		dst[2*half+i] = -folded[half-1-i] * scale
		dst[3*half+i] = -folded[i] * scale
	}
}
