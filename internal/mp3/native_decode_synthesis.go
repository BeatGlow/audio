package mp3

import "math"

// ISO/IEC 11172-3 Table B.9 specifies these alias reduction parameters.
// Convert them to cosine and sine weights with the given normalization.
var mpeg1Alias = func() [8][2]float64 {
	var weights [8][2]float64
	for i, c := range [...]float64{-0.6, -0.535, -0.33, -0.185, -0.095, -0.041, -0.0142, -0.0037} {
		norm := math.Sqrt(1 + c*c)
		weights[i] = [2]float64{1 / norm, c / norm}
	}
	return weights
}()

func mpeg1IMDCTCoefficient(n, i, k int) float64 {
	return math.Cos(math.Pi * float64((2*i+1+n/2)*(2*k+1)) / float64(2*n))
}

func mpeg1Window(n, i int) float64 {
	return math.Sin(math.Pi * (float64(i) + 0.5) / float64(n))
}

// The direct transform matrices include the corresponding window weights
// (ISO/IEC 11172-3 sections 2.4.3.4.10.2 and 2.4.3.4.10.3).
var mpeg1LongIMDCT = func() [4][36][18]float64 {
	var matrix [4][36][18]float64
	for i := range 36 {
		normal := mpeg1Window(36, i)
		var start, stop float64
		switch {
		case i < 6:
			start = normal
		case i < 12:
			start, stop = normal, mpeg1Window(12, i-6)
		case i < 18:
			start, stop = normal, 1
		case i < 24:
			start, stop = 1, normal
		case i < 30:
			start, stop = mpeg1Window(12, i-18), normal
		default:
			stop = normal
		}
		for k := range 18 {
			c := mpeg1IMDCTCoefficient(36, i, k)
			matrix[0][i][k] = c * normal
			matrix[1][i][k] = c * start
			matrix[3][i][k] = c * stop
		}
	}
	return matrix
}()

var mpeg1ShortIMDCT = func() [12][6]float64 {
	var matrix [12][6]float64
	for i := range matrix {
		for k := range matrix[i] {
			matrix[i][k] = mpeg1Window(12, i) * mpeg1IMDCTCoefficient(12, i, k)
		}
	}
	return matrix
}()

var mpeg1PolyphaseMatrix = func() [64][32]float64 {
	var matrix [64][32]float64
	for i := range matrix {
		for k := range matrix[i] {
			matrix[i][k] = math.Cos(math.Pi * float64((16+i)*(2*k+1)) / 64)
		}
	}
	return matrix
}()

type mpeg1SynthesisFilter struct {
	overlap [32][18]float64
	history [16][64]float64
	head    int
}

func (f *mpeg1SynthesisFilter) synthesize(
	spectrum *[mpeg1GranuleSamples]float64, g MPEG1Granule, dst []float32, stride int,
) {
	longSubbands := 32
	if g.BlockType == 2 {
		longSubbands = 0
		if g.MixedBlock {
			longSubbands = 2
		}
	}
	for subband := 1; subband < longSubbands; subband++ {
		first := 18 * subband
		for i, weight := range mpeg1Alias {
			low, high := first-1-i, first+i
			x, y := spectrum[low], spectrum[high]
			spectrum[low] = x*weight[0] - y*weight[1]
			spectrum[high] = y*weight[0] + x*weight[1]
		}
	}

	var slots [18][32]float64
	for subband := range 32 {
		input := spectrum[18*subband : 18*(subband+1)]
		var output [36]float64
		if subband < longSubbands {
			block := g.BlockType
			if g.MixedBlock && subband < 2 {
				block = 0 // Mixed start and stop windows also keep these subbands normal.
			}
			for i, row := range &mpeg1LongIMDCT[block] {
				for k, coefficient := range row {
					output[i] += input[k] * coefficient
				}
			}
		} else {
			for window := range 3 {
				for i, row := range mpeg1ShortIMDCT {
					var sample float64
					for k, coefficient := range row {
						sample += input[3*k+window] * coefficient
					}
					output[6+window*6+i] += sample
				}
			}
		}
		for slot := range slots {
			sample := output[slot] + f.overlap[subband][slot]
			if slot&subband&1 != 0 {
				sample = -sample
			}
			slots[slot][subband] = sample
			f.overlap[subband][slot] = output[slot+18]
		}
	}
	for slot := range slots {
		f.polyphase(&slots[slot], dst[32*slot*stride:], stride)
	}
}

// ISO/IEC 11172-3 Figure A.2. The 16 vectors form the circular V buffer.
// U uses the first half of each even-aged vector and the second half of
// each odd-aged vector. Accumulate U times D directly into the output.
func (f *mpeg1SynthesisFilter) polyphase(bands *[32]float64, dst []float32, stride int) {
	f.head = (f.head - 1) & 15
	current := &f.history[f.head]
	for i, row := range mpeg1PolyphaseMatrix {
		var sum float64
		for k, coefficient := range row {
			sum += bands[k] * coefficient
		}
		current[i] = sum
	}
	for j := range 32 {
		var sample float64
		for age := range 16 {
			vector := &f.history[(f.head+age)&15]
			sample += vector[(age&1)*32+j] * mpeg1SynthesisWindow[age*32+j]
		}
		dst[j*stride] = float32(sample)
	}
}
