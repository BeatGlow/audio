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

// The long IMDCT has nine distinct rows in each output half. The other
// rows are their reflections, with reversed sign in the first half.
var mpeg1LongIMDCT = func() [18][18]float64 {
	var matrix [18][18]float64
	for i := range matrix {
		row := i
		if i >= 9 {
			row += 9
		}
		for k := range matrix[i] {
			matrix[i][k] = mpeg1IMDCTCoefficient(36, row, k)
		}
	}
	return matrix
}()

// Normal, start, and stop windows (ISO/IEC 11172-3 section 2.4.3.4.10.3).
var mpeg1LongWindows = func() [4][36]float64 {
	var windows [4][36]float64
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
		windows[0][i] = normal
		windows[1][i] = start
		windows[3][i] = stop
	}
	return windows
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

var mpeg1PolyphaseDCT = func() [32][16]float64 {
	var matrix [32][16]float64
	for i := range matrix {
		for k := range matrix[i] {
			matrix[i][k] = math.Cos(math.Pi * float64(i*(2*k+1)) / 64)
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
	spectrum *[mpeg1GranuleSamples]float64, g LayerIIIGranule, dst []float32, stride int,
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
		for len(input) > 0 && input[len(input)-1] == 0 {
			input = input[:len(input)-1]
		}
		switch {
		case len(input) == 0:
			// The current granule contributes only overlap from the last.
		case subband < longSubbands:
			block := g.BlockType
			if g.MixedBlock && subband < 2 {
				block = 0 // Mixed start and stop windows also keep these subbands normal.
			}
			synthesizeLongIMDCT(input, block, &output)
		default:
			for window := range 3 {
				for i, row := range mpeg1ShortIMDCT {
					var sample float64
					for k, coefficient := range row {
						index := 3*k + window
						if index >= len(input) {
							break
						}
						sample += input[index] * coefficient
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

func synthesizeLongIMDCT(input []float64, block uint8, output *[36]float64) {
	window := &mpeg1LongWindows[block]
	for i, row := range &mpeg1LongIMDCT {
		var sample float64
		for k, value := range input {
			sample += value * row[k]
		}
		if i < 9 {
			reflect := 17 - i
			output[i], output[reflect] = sample*window[i], -sample*window[reflect]
		} else {
			n := i + 9
			reflect := 53 - n
			output[n], output[reflect] = sample*window[n], sample*window[reflect]
		}
	}
}

// ISO/IEC 11172-3 Figure A.2. The 16 vectors form the circular V buffer.
// U uses the first half of each even-aged vector and the second half of
// each odd-aged vector. Accumulate U times D directly into the output.
func (f *mpeg1SynthesisFilter) polyphase(bands *[32]float64, dst []float32, stride int) {
	f.head = (f.head - 1) & 15
	current := &f.history[f.head]
	// The matrix uses DCT rows 16 through 79. Fold mirrored subbands
	// using the even and odd row symmetries, then reflect the 32
	// distinct DCT rows into the synthesis vector.
	var folded [2][16]float64
	for k := range folded[0] {
		low, high := bands[k], bands[31-k]
		folded[0][k], folded[1][k] = low+high, low-high
	}
	var dct [32]float64
	mpeg1PolyphaseTransform(&dct, &folded)
	copy(current[:16], dct[16:])
	current[16] = 0
	for i := 17; i < 48; i++ {
		current[i] = -dct[48-i]
	}
	for i := 48; i < 64; i++ {
		current[i] = -dct[i-48]
	}
	// Visit a contiguous half-vector and window segment for each age.
	// Each output still accumulates the contributions in age order.
	var samples [32]float64
	for age := range 16 {
		vector := &f.history[(f.head+age)&15]
		half := (*[32]float64)(vector[(age&1)*32:])
		window := (*[32]float64)(mpeg1SynthesisWindow[age*32:])
		for j := range samples {
			samples[j] += half[j] * window[j]
		}
	}
	for j, sample := range samples {
		dst[j*stride] = float32(sample)
	}
}
