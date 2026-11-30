package aaclc

import (
	"math/bits"
	"slices"
)

type encoderBits struct {
	data []byte
	used int
}

func (w *encoderBits) put(value uint32, count int) {
	for count > 0 {
		if w.used == 0 {
			w.data = append(w.data, 0)
		}
		take := min(8-w.used, count)
		count -= take
		field := value >> count & (1<<take - 1)
		w.data[len(w.data)-1] |= byte(field << (8 - w.used - take))
		w.used = (w.used + take) & 7
	}
}

func bestEncoderBook(values []int, peak int) (best, cost int) {
	// Escape coding covers the entire quantizer range.
	best, cost = 11, encodeTuples(nil, 11, values)
	for book := 1; book < 11; book++ {
		if spectralBookShapes[book].largestMagnitude() < peak {
			continue
		}
		if candidate := encodeTuples(nil, book, values); candidate < cost {
			best, cost = book, candidate
		}
	}
	return best, cost
}

// encodeTuples writes spectral Huffman tuples. A nil writer counts the bits.
func encodeTuples(w *encoderBits, book int, values []int) int {
	shape := spectralBookShapes[book]
	limit := shape.largestMagnitude()
	cost := 0
	for tuple := range slices.Chunk(values, shape.width) {
		symbol, signs, signCount := 0, uint32(0), 0
		for _, q := range tuple {
			if shape.bias != 0 {
				symbol = symbol*shape.radix + q + shape.bias
				continue
			}
			magnitude := q
			if q < 0 {
				magnitude = -q
			}
			symbol = symbol*shape.radix + min(magnitude, limit)
			if q != 0 {
				signs <<= 1
				if q < 0 {
					signs++
				}
				signCount++
			}
		}
		word, wordBits := spectralCode(book, symbol)
		cost += wordBits + signCount
		if w != nil {
			w.put(word, wordBits)
			w.put(signs, signCount)
		}
		if book != 11 {
			continue
		}
		for _, q := range tuple {
			if q < 0 {
				q = -q
			}
			if q < 16 {
				continue
			}
			exp := bits.Len(uint(q)) - 1
			prefix := exp - 4
			cost += prefix + 1 + exp
			if w != nil {
				w.put(((1<<prefix)-1)<<1, prefix+1)
				w.put(uint32(q^(1<<exp)), exp)
			}
		}
	}
	return cost
}
