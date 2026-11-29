package dts

import "math"

const coreSubbands = 32

// Two adjacent blocks of the 32-sample synthesis stage share one
// polyphase convolution. pending is the contribution to the following
// block from the history available at the current block.
type coreQMF struct {
	history [16][coreSubbands]float64
	pending [coreSubbands]float64
	current int
}

var coreCosine = makeCoreCosine()

// §C.3.6 decomposes the 32-band modulation into two 16-point cosine
// matrices with a scale factor on each row.
func makeCoreCosine() (matrix [2][16][16]float64) {
	for k := range 16 {
		angle := float64(2*k+1) * math.Pi
		for i := range 16 {
			matrix[0][k][i] = math.Cos(float64(2*i+1) * angle / 64)
			matrix[1][k][i] = math.Cos(float64(i) * angle / 32)
		}
	}
	return matrix
}

var coreModulationGain = makeCoreModulationGain()

func makeCoreModulationGain() (gain [2][16]float64) {
	for k := range 16 {
		angle := float64(2*k+1) * math.Pi / 128
		gain[0][k] = 0.125 / math.Cos(angle)
		gain[1][k] = -0.125 / math.Sin(angle)
	}
	return gain
}

func (q *coreQMF) synthesize(subbands *[coreSubbands]float64, dst []float32, fir *[512]float64) {
	current := &q.history[q.current]
	var even, odd [16]float64
	even[0] = subbands[0] + subbands[1]
	odd[0] = subbands[0]
	for i := 1; i < 16; i++ {
		base := 2 * i
		even[i] = subbands[base] + subbands[base+1]
		odd[i] = subbands[base] + subbands[base-1]
	}
	for k := range 16 {
		a := 0.0
		b := odd[0] * coreCosine[1][k][0]
		a += even[0] * coreCosine[0][k][0]
		for i := 1; i < 16; i++ {
			a += even[i] * coreCosine[0][k][i]
			b += odd[i] * coreCosine[1][k][i]
		}
		current[k] = (a + b) * coreModulationGain[0][k]
		current[31-k] = (a - b) * coreModulationGain[1][k]
	}

	// The source describes the synthesis gain as rScale. Normalize the
	// result to the conventional float PCM scale.
	const pcmGain = math.Sqrt2 / (1 << 16)
	for i := range coreSubbands {
		sample, pending := q.pending[i], 0.0
		for pair := range 8 {
			block := &q.history[(q.current+2*pair)%len(q.history)]
			a, b := block[i], block[31-i]
			tap := 64*pair + i
			sample += (a - b) * fir[tap]
			pending -= (a + b) * fir[tap+32]
		}
		dst[i] = float32(sample * pcmGain)
		q.pending[i] = pending
	}
	q.current = (q.current + len(q.history) - 1) % len(q.history)
}
