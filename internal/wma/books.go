package wma

import "sync"

type codebook map[uint32]int

func (book codebook) read(r *bitReader) int {
	key := uint32(1)
	for width := 1; width <= 24 && r.err == nil; width++ {
		key = key<<1 | uint32(r.read(1))
		if value, found := book[key]; found && r.err == nil {
			return value
		}
	}
	if r.err == nil {
		r.err = malformed("invalid Huffman code")
	}
	return 0
}

type coefficient struct {
	skip  int
	level int
}

type wmaBooks struct {
	scale   codebook
	gain    codebook
	coeff   [6]codebook
	symbols [6][]coefficient
}

var books = sync.OnceValue(func() wmaBooks {
	b := wmaBooks{
		scale: makeBook(scaleCodes[:], scaleWidths[:]),
		gain:  make(codebook, len(gainSymbols)),
	}
	prefix := uint32(0)
	for _, entry := range gainSymbols {
		width := entry[1]
		b.gain[1<<width|prefix>>(13-width)] = int(entry[0])
		prefix += 1 << (13 - width)
	}
	for i, counts := range coefficientLevels {
		b.coeff[i] = makeBook(coefficientCodes[i], coefficientWidths[i])
		symbols := make([]coefficient, 2, len(b.coeff[i]))
		for level, runs := range counts {
			for run := range int(runs) {
				symbols = append(symbols, coefficient{skip: run, level: level + 1})
			}
		}
		b.symbols[i] = symbols
	}
	return b
})

func makeBook(codes []uint32, widths []uint8) codebook {
	book := make(codebook, len(codes))
	for i, code := range codes {
		book[1<<widths[i]|code] = i
	}
	return book
}
