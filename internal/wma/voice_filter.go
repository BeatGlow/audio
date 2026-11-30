package wma

import (
	"math"
	"sync"

	"github.com/BeatGlow/audio/dsp/fourier"
)

const (
	voiceHalf      = voiceFrameSamples / 2
	voiceTransform = 128
	voiceTail      = 47
)

type voicePostfilter struct {
	flags           uint32
	head, low, high int
	speech          [16]float32
	zeros           []float32
	filtered        [voiceHalf + 16]float32
	overlap         [voiceTail]float32
	gain, dc0, dc1  float32
}

func (p *voicePostfilter) init(order int, flags uint32, low, high int) {
	p.flags = flags
	p.head = order
	p.low, p.high = low, high
	if flags&1 != 0 {
		p.zeros = make([]float32, high+voiceHalf)
	}
}

func (p *voicePostfilter) apply(dst, speech []float32, previous, current []float64, kind int, pitches []int) {
	if p.flags&1 == 0 {
		copy(dst, speech)
		return
	}
	for i := range 2 {
		from := i * voiceHalf
		var coeff [16]float32
		lpc := coeff[:p.head]
		voiceLPC(lpc, previous, current, 0.5*float64(i+1))
		p.half(dst[from:from+voiceHalf], speech[from:from+voiceHalf], lpc, kind, pitches[0]/4)
	}
}

func (p *voicePostfilter) half(dst, speech, lpc []float32, kind, pitch int) {
	even := p.high
	var input [voiceHalf + 16]float32
	copy(input[:p.head], p.speech[:p.head])
	copy(input[p.head:], speech)
	copy(p.speech[:p.head], input[voiceHalf:])
	for i, value := range speech {
		for j, a := range lpc {
			value += a * input[p.head+i-j-1]
		}
		p.zeros[even+i] = value
	}
	excitation := p.zeros[even:]
	var smooth [voiceHalf]float32
	if kind > 1 {
		best, dot := 0, float32(0)
		for lag := max(p.low, pitch-3); lag <= min(p.high, pitch+3); lag++ {
			prior := p.zeros[even-lag : even-lag+voiceHalf]
			if v := voiceDot(excitation, prior); v > dot {
				best, dot = lag, v
			}
		}
		if best != 0 {
			delayed := p.zeros[even-best : even-best+voiceHalf]
			power := voiceDot(delayed, delayed)
			if power > 0 {
				factor := float32(0.625)
				if power > dot {
					factor = power / (power + 0.6*dot)
				}
				for i, v := range delayed {
					smooth[i] = v + factor*(excitation[i]-v)
				}
				excitation = smooth[:]
			}
		}
	}
	voiceSynthesize(p.filtered[:], p.head, excitation, lpc)
	clean := p.filtered[p.head : p.head+voiceHalf]
	var block [voiceTransform]float32
	if kind == 0 {
		copy(block[:], clean)
	} else {
		block = voiceWiener(clean, lpc, int(p.flags>>2&15), p.flags&64 != 0, kind == 1)
	}
	for i, value := range p.overlap {
		block[i] += value
	}
	copy(p.overlap[:], block[voiceHalf:voiceHalf+voiceTail])
	copy(p.filtered[:p.head], clean[voiceHalf-p.head:])
	copy(p.zeros[:even], p.zeros[voiceHalf:])
	var energy, post float32
	for i, value := range speech {
		energy += float32(math.Abs(float64(value)))
		post += float32(math.Abs(float64(block[i])))
	}
	const alpha = float32(0.99)
	level := float32(0)
	if post != 0 {
		level = float32(float64(1-alpha) * float64(energy) / float64(post))
	}
	for i := range dst {
		p.gain = alpha*p.gain + level
		sample := block[i] * p.gain
		if p.flags>>7&15 > 8 {
			stage := float32(0.93980580475)*sample + float32(1.9330735188)*p.dc0 - float32(0.93589198496)*p.dc1
			sample = stage - float32(1.99997)*p.dc0 + p.dc1
			p.dc0, p.dc1 = stage, p.dc0
		}
		dst[i] = sample
	}
}

func voiceDot(a, b []float32) float32 {
	var value float32
	for i, v := range a {
		value += v * b[i]
	}
	return value
}

func voiceTilt(values []float32) float32 {
	return (values[0] + voiceDot(values[:len(values)-1], values[1:])) / (1 + voiceDot(values, values))
}

func voiceTiltFilter(values []float32, factor float32) {
	for i := len(values) - 1; i > 0; i-- {
		values[i] -= factor * values[i-1]
	}
}

type voicePhaseTables struct {
	cosine, sine [64][64]float64
	reference    [64]float64
}

var voicePhases = sync.OnceValue(func() *voicePhaseTables {
	tables := new(voicePhaseTables)
	for k := range 64 {
		for n := range 64 {
			tables.cosine[k][n] = math.Cos(math.Pi * float64(k*n) / 63)
			tables.sine[k][n] = math.Sin(math.Pi * float64((k+1)*(n+1)) / 65)
		}
		at := k + 1
		for _, index := range [2]int{at, 130 - at} {
			n := index / 2
			theta := 2 * math.Pi * float64(n) / 65
			term := math.Sin(theta)
			if index%2 != 0 {
				term = math.Cos(theta)
			}
			if index == at {
				term = -term
			}
			tables.reference[k] += term
		}
	}
	return tables
})

func voicePhaseShift(input []float32) (phase [64]float32, reference float32) {
	table := voicePhases()
	var cosine [64]float32
	for k, row := range table.cosine {
		var sum float64
		for j, v := range input {
			factor := 2.0
			if j == 0 || j == 63 {
				factor = 1
			}
			sum += factor * row[j] * float64(v)
		}
		cosine[k] = float32(sum / 64)
	}
	for k, row := range table.sine {
		var sum float64
		for j, v := range cosine {
			sum += row[j] * float64(v)
		}
		phase[k] = float32(sum / 32)
	}
	// The FFmpeg oracle derives this phase from its 65-point intermediate
	// transform. Compute the same value directly with bounded arrays.
	var edge float64
	for k, v := range cosine {
		edge += float64(v) * table.reference[k]
	}
	return phase, float32(edge)
}

func voiceBin(magnitude, phase float32) complex128 {
	index := min(max(int(phase), -255), 255)
	sine, cosine := math.Sincos((math.Abs(float64(index)) + 0.5) * math.Pi / 512)
	if index < 0 {
		sine = -sine
	}
	return complex(float64(magnitude*float32(cosine)), float64(magnitude*float32(sine)))
}

func voiceTransformReal(samples []float32) []complex128 {
	var input [voiceTransform]complex128
	for i, v := range samples {
		input[i] = complex(float64(v), 0)
	}
	return fourier.FFT(input[:])
}

func voiceInverseReal(spectrum []complex128) (samples [voiceTransform]float32) {
	spectrum[0] = complex(real(spectrum[0]), 0)
	spectrum[64] = complex(real(spectrum[64]), 0)
	for i := 1; i < 64; i++ {
		z := spectrum[i]
		spectrum[128-i] = complex(real(z), -imag(z))
	}
	for i, v := range fourier.IFFT(spectrum) {
		samples[i] = float32(real(v) * voiceTransform)
	}
	return samples
}

func voiceWiener(clean, lpc []float32, strength int, tilt, fixed bool) [voiceTransform]float32 {
	var vector [voiceTransform]float32
	vector[0] = 1
	copy(vector[1:], lpc)
	voiceTiltFilter(vector[:len(lpc)+2], 0.7*voiceTilt(lpc))
	transformed := voiceTransformReal(vector[:])
	var power, magnitudes [65]float32
	low, high := float32(math.Inf(1)), float32(math.Inf(-1))
	for i := range power {
		z := transformed[i]
		if i == 64 {
			z = complex(real(transformed[32]), 0)
		}
		re, im := float32(real(z)), float32(imag(z))
		power[i] = float32(math.Log10(float64(max(re*re+im*im, 1e-30))))
		low, high = min(low, power[i]), max(high, power[i])
	}
	norm := high - low
	inverse := float32(0)
	if norm > 0 {
		inverse = 64 / norm
	}
	factor := norm * (5.0 / 14.7)
	if fixed {
		factor = norm * (5.0 / 13)
	}
	angle := float64(factor) * (8 * math.Ln10 / math.Pi)
	for i, value := range power {
		index := min(max(int(math.RoundToEven(float64((high-value)*inverse-1))), 0), 63)
		gain := voicePower[64*strength+index]
		power[i] = float32(angle * float64(gain))
		x := max((float64(gain*factor)-0.0295)*70.570526123, 0)
		j := int(x)
		if j <= 127 {
			magnitudes[i] = voiceEnergy[j]
		} else {
			magnitudes[i] = voiceEnergy[127] * float32(math.Pow(1.0331663, float64(j-127)))
		}
	}
	phase, edge := voicePhaseShift(power[:64])
	var impulse [voiceTransform]complex128
	impulse[0] = voiceBin(magnitudes[0], edge)
	for i := 1; i < 64; i++ {
		offset := edge
		if i%2 != 0 {
			offset = -offset
		}
		impulse[i] = voiceBin(magnitudes[i], offset-2*phase[i-1])
	}
	impulse[32] = complex(real(voiceBin(magnitudes[64], edge-2*phase[63])), imag(impulse[32]))
	response := voiceInverseReal(impulse[:])
	if tilt {
		response[voiceTail-1] = 0
		voiceTiltFilter(response[:voiceTail], -1.8*voiceTilt(response[:voiceTail-1]))
	}
	coeff := response[:voiceTail]
	if power := voiceDot(coeff, coeff); power > 0 {
		scale := float32(math.Sqrt(1/float64(power)) / 64)
		for i := range coeff {
			coeff[i] *= scale
		}
	}
	filter, speech := voiceTransformReal(coeff), voiceTransformReal(clean)
	for i := range filter[:65] {
		filter[i] *= speech[i]
	}
	return voiceInverseReal(filter)
}
