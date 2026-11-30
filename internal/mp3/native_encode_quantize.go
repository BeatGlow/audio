package mp3

import (
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
)

const (
	mpeg1Region0Count     = 7
	mpeg1Region1Count     = 7
	mpeg1FirstEscapeBook  = 16
	mpeg1SecondEscapeBook = 24
	mpeg1MaxLevel         = len(mpeg1Power43) - 1
)

type mpeg1EncodeGranule struct {
	values    [mpeg1GranuleSamples]int16
	bits      int
	bigEnd    int
	countEnd  int
	gain      int
	books     [3]int
	countBook int
}

func (g *mpeg1EncodeGranule) writeSideInfo(w *mpeg1EncodeBits) {
	// ISO/IEC 11172-3:1993 section 2.4.1.7, normal long-block fields.
	w.write(g.bits, 12)
	w.write(g.bigEnd/2, 9)
	w.write(g.gain, 8)
	w.write(0, 4) // scalefac_compress: no scalefactors
	w.write(0, 1) // window_switching_flag: normal long block
	for _, book := range g.books {
		w.write(book, 5)
	}
	w.write(mpeg1Region0Count, 4)
	w.write(mpeg1Region1Count, 3)
	w.write(0, 2) // preflag, scalefac_scale
	w.write(g.countBook, 1)
}

func (g *mpeg1EncodeGranule) writeMainData(w *mpeg1EncodeBits, bands *layerIIIBandLimits) {
	bounds := g.pairBounds(bands)
	for i, number := range g.books {
		if number == 0 {
			continue
		}
		book := mpeg1PairEncodingBooks[number]
		for j := bounds[i]; j < bounds[i+1]; j += 2 {
			x, y := g.values[j], g.values[j+1]
			code := book.word(mpeg1EncodeMagnitude(x), mpeg1EncodeMagnitude(y))
			w.write(int(code.bits), int(code.length))
			mpeg1WriteValue(w, x, book.linbits)
			mpeg1WriteValue(w, y, book.linbits)
		}
	}
	book := mpeg1Count1Books[g.countBook]
	for i := g.bigEnd; i < g.countEnd; i += 4 {
		quad := g.values[i : i+4]
		code := book.words[mpeg1EncodeQuad(quad)]
		w.write(int(code.bits), int(code.length))
		for _, value := range quad {
			mpeg1WriteValue(w, value, 0)
		}
	}
}

func mpeg1WriteValue(w *mpeg1EncodeBits, value int16, linbits int) {
	if linbits != 0 && mpeg1EncodeMagnitude(value) >= 15 {
		w.write(mpeg1EncodeMagnitude(value)-15, linbits)
	}
	switch {
	case value < 0:
		w.write(1, 1)
	case value > 0:
		w.write(0, 1)
	}
}

func mpeg1EncodeMagnitude(value int16) int {
	if value < 0 {
		return -int(value)
	}
	return int(value)
}

func mpeg1QuantizeSpectrum(
	spectrum *MPEG1LongSpectrum, budget int, bands *layerIIIBandLimits,
) (mpeg1EncodeGranule, error) {
	var best mpeg1EncodeGranule
	var maxMagnitude, bestError float64
	var lines [mpeg1GranuleSamples]mpeg1QuantizeLine
	active := lines[:0]
	for i, value := range spectrum {
		x := math.Abs(float64(value))
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return best, fmt.Errorf("MP3 encoder needs a finite spectrum: %w", audio.ErrFormat)
		}
		if x == 0 {
			continue
		}
		active = append(active, mpeg1QuantizeLine{
			magnitude: x,
			power:     math.Sqrt(x * math.Sqrt(x)),
			index:     i,
			negative:  value < 0,
		})
		maxMagnitude = max(maxMagnitude, x)
		bestError += x * x // Empty granule is always a legal candidate.
	}
	if maxMagnitude == 0 {
		return best, nil
	}

	// At either end, smaller gains would saturate the largest coefficient,
	// or larger gains would quantize every coefficient to zero.
	lowest := int(math.Floor(210 + 4*math.Log2(maxMagnitude/mpeg1Power43[mpeg1MaxLevel])))
	highest := int(math.Ceil(210 + 4*math.Log2(2*maxMagnitude)))
	lowest = min(255, max(0, lowest))
	highest = min(255, max(lowest, highest))
	budget = min(budget, 4095) // part2_3_length has 12 bits.
	for gain := lowest; gain <= highest; gain++ {
		candidate, distortion := mpeg1QuantizeGain(active, gain, bestError)
		if distortion >= bestError {
			continue
		}
		if candidate.planHuffman(bands, budget) {
			best, bestError = candidate, distortion
		}
	}
	return best, nil
}

type mpeg1QuantizeLine struct {
	magnitude, power float64
	index            int
	negative         bool
}

var mpeg1QuantizeMidpoints = func() [mpeg1MaxLevel]float64 {
	var midpoints [mpeg1MaxLevel]float64
	for level := range midpoints {
		midpoints[level] = mpeg1Power43[level] + mpeg1Power43[level+1]
	}
	return midpoints
}()

func mpeg1QuantizeGain(lines []mpeg1QuantizeLine, gain int, bestError float64) (mpeg1EncodeGranule, float64) {
	// ISO/IEC 11172-3:1993 section 2.4.3.4.7.1 dequantizes a magnitude
	// as level^(4/3) times the global gain step. Invert that expression
	// using the cached magnitude^(3/4). Round in the dequantized domain
	// so the choice still minimizes error between adjacent levels.
	step := math.Exp2(float64(gain-210) / 4)
	inverse := 1 / step
	inversePower := math.Exp2(float64(210-gain) * 3 / 16)
	candidate := mpeg1EncodeGranule{gain: gain}
	var distortion float64
	for _, line := range lines {
		scaled := line.magnitude * inverse
		var level int
		switch {
		case scaled <= 0.5: // Below or at the midpoint between levels zero and one.
		case scaled >= mpeg1Power43[mpeg1MaxLevel]:
			level = mpeg1MaxLevel
		default:
			level = min(int(line.power*inversePower), mpeg1MaxLevel)
			// Roundoff in the split power can put the estimate above a level boundary.
			if scaled < mpeg1Power43[level] {
				level--
			}
			if 2*scaled > mpeg1QuantizeMidpoints[level] {
				level++
			}
		}
		errorValue := line.magnitude - step*mpeg1Power43[level]
		distortion += errorValue * errorValue
		// Any remaining lines can only increase the distortion.
		if distortion >= bestError {
			return candidate, distortion
		}
		if level == 0 {
			continue
		}
		candidate.countEnd = line.index + 1
		if level > 1 {
			candidate.bigEnd = (line.index + 2) &^ 1
		}
		if line.negative {
			level = -level
		}
		candidate.values[line.index] = int16(level)
	}
	return candidate, distortion
}

func (g *mpeg1EncodeGranule) pairBounds(bands *layerIIIBandLimits) [4]int {
	return [4]int{
		0, min(g.bigEnd, bands.long[mpeg1Region0Count+1]),
		min(g.bigEnd, bands.long[mpeg1Region0Count+mpeg1Region1Count+2]), g.bigEnd,
	}
}

func (g *mpeg1EncodeGranule) planHuffman(bands *layerIIIBandLimits, budget int) bool {
	// Each count1 group consumes four positions after the last big-value
	// pair. Include one more pair if the final group would overrun 576.
	last := g.countEnd
	tail := max(0, last-g.bigEnd)
	g.countEnd = g.bigEnd + ((tail + 3) &^ 3)
	if g.countEnd > len(g.values) {
		g.bigEnd += 2
		g.countEnd = len(g.values)
	}

	bounds := g.pairBounds(bands)
	for region := range g.books {
		number, bits := mpeg1ChoosePairBook(g.values[bounds[region]:bounds[region+1]], budget-g.bits)
		if number < 0 {
			return false
		}
		g.books[region] = number
		g.bits += bits
	}

	var countBits [2]int
	for i := g.bigEnd; i < g.countEnd; i += 4 {
		index := mpeg1EncodeQuad(g.values[i : i+4])
		for number, book := range mpeg1Count1Books {
			countBits[number] += int(book.words[index].length)
		}
		for _, value := range g.values[i : i+4] {
			if value != 0 {
				countBits[0]++
				countBits[1]++
			}
		}
	}
	if countBits[1] < countBits[0] {
		g.countBook = 1
	}
	g.bits += countBits[g.countBook]
	return g.bits <= budget
}

func mpeg1EncodeQuad(values []int16) int {
	var pattern int
	for _, value := range values {
		pattern <<= 1
		if value != 0 {
			pattern++
		}
	}
	return pattern
}

type mpeg1PairEncodingBook struct {
	words    []mpeg1HuffmanWord
	width    int
	linbits  int
	maxLevel int
}

func (b mpeg1PairEncodingBook) word(x, y int) mpeg1HuffmanWord {
	return b.words[min(x, b.width-1)*b.width+min(y, b.width-1)]
}

var mpeg1PairEncodingBooks = func() [32]mpeg1PairEncodingBook {
	var books [32]mpeg1PairEncodingBook
	for i := 1; i < len(books); i++ {
		base := i
		switch {
		case i >= mpeg1SecondEscapeBook:
			base = mpeg1SecondEscapeBook
		case i >= mpeg1FirstEscapeBook:
			base = mpeg1FirstEscapeBook
		}
		huffman := mpeg1HuffmanBooks[base]
		linbits := mpeg1HuffmanLinbits[i]
		maxLevel := huffman.width - 1
		if linbits != 0 {
			maxLevel += (1 << linbits) - 1
		}
		books[i] = mpeg1PairEncodingBook{
			words: huffman.words, width: huffman.width, linbits: linbits, maxLevel: maxLevel,
		}
	}
	return books
}()

func mpeg1ChoosePairBook(values []int16, budget int) (number, length int) {
	var peak, signBits, escaped int
	for _, value := range values {
		level := mpeg1EncodeMagnitude(value)
		peak = max(peak, level)
		if level > 0 {
			signBits++
		}
		if level >= 15 {
			escaped++
		}
	}
	if peak == 0 {
		return 0, 0
	}
	number, length = -1, budget+1
	for i := 1; i < len(mpeg1PairEncodingBooks); i++ {
		book := &mpeg1PairEncodingBooks[i]
		if peak > book.maxLevel {
			continue
		}
		bits := signBits + escaped*book.linbits
		for j := 0; j < len(values) && bits < length; j += 2 {
			code := book.word(mpeg1EncodeMagnitude(values[j]), mpeg1EncodeMagnitude(values[j+1]))
			bits += int(code.length)
		}
		if bits < length {
			number, length = i, bits
		}
		// Books in each escape family share the same words and their
		// linbits increase with the book number. The first fitting book
		// has the lowest cost in its family and wins ties.
		if i >= mpeg1SecondEscapeBook {
			break
		}
		if i >= mpeg1FirstEscapeBook {
			i = mpeg1SecondEscapeBook - 1
		}
	}
	return number, length
}
