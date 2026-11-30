package aaclc

import "math/bits"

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

const (
	encoderEscapeBook = 11
	pairCostLimit     = 12 // Maximum magnitude of the non-escape pair books.
	pairCostRadix     = 2*pairCostLimit + 1
	quadCostLimit     = 2
	quadCostRadix     = 2*quadCostLimit + 1
	booksPerCostWord  = 4
	bitsPerBookCost   = 16
)

// Each 16-bit lane stores one book's cost. Even a frame of maximum-length
// codewords fits in these lanes, so addition accumulates all costs directly.
var encoderPairCosts = func() (table [pairCostRadix * pairCostRadix][2]uint64) {
	for index := range table {
		values := [2]int{index/pairCostRadix - pairCostLimit, index%pairCostRadix - pairCostLimit}
		table[index][0] = packBookCosts(5, 9, values[:])
		table[index][1] = packBookCosts(9, encoderEscapeBook+1, values[:])
	}
	return table
}()

var encoderQuadCosts = func() (table [quadCostRadix * quadCostRadix * quadCostRadix * quadCostRadix]uint64) {
	for index := range table {
		var values [4]int
		for i, digits := len(values)-1, index; i >= 0; i-- {
			values[i] = digits%quadCostRadix - quadCostLimit
			digits /= quadCostRadix
		}
		table[index] = packBookCosts(1, 5, values[:])
	}
	return table
}()

func packBookCosts(first, end int, values []int) (costs uint64) {
	for book := first; book < end; book++ {
		costs |= uint64(encoderWordCost(book, values)) << ((book - first) * bitsPerBookCost)
	}
	return costs
}

func encoderWordCost(book int, values []int) int {
	shape := spectralBookShapes[book]
	symbol, signs := 0, 0
	for _, q := range values {
		if quantizedMagnitude(q) > shape.largestMagnitude() {
			return 0
		}
		if shape.bias == 0 {
			if q != 0 {
				signs++
			}
			q = quantizedMagnitude(q)
		}
		symbol = symbol*shape.radix + q + shape.bias
	}
	_, length := spectralCode(book, symbol)
	return length + signs
}

var encoderEscapeCosts = func() (table [17 * 17]uint8) {
	const radix = 17
	for index := range table {
		values := [2]int{index / radix, index % radix}
		table[index] = uint8(encoderWordCost(encoderEscapeBook, values[:]))
	}
	return table
}()

func bestEncoderBook(values []int, peak int) (best, cost int) {
	if peak > pairCostLimit {
		return encoderEscapeBook, escapeTupleCost(values)
	}
	var costs [3]uint64
	const pairBias = pairCostLimit * (pairCostRadix + 1)
	for i := 0; i < len(values); i += 2 {
		entry := encoderPairCosts[values[i]*pairCostRadix+values[i+1]+pairBias]
		costs[1] += entry[0]
		costs[2] += entry[1]
	}
	if peak <= quadCostLimit {
		const quadBias = quadCostLimit * (125 + 25 + 5 + 1)
		for i := 0; i < len(values); i += 4 {
			index := 125*values[i] + 25*values[i+1] + 5*values[i+2] + values[i+3] + quadBias
			costs[0] += encoderQuadCosts[index]
		}
	}
	best, cost = encoderEscapeBook, packedBookCost(costs, encoderEscapeBook)
	// Preserve the original tie order, starting with the escape book and
	// considering every eligible alternative in book-number order.
	for book := 1; book < encoderEscapeBook; book++ {
		if spectralBookShapes[book].largestMagnitude() >= peak {
			if candidate := packedBookCost(costs, book); candidate < cost {
				best, cost = book, candidate
			}
		}
	}
	return best, cost
}

func packedBookCost(costs [3]uint64, book int) int {
	slot := book - 1
	return int(uint16(costs[slot/booksPerCostWord] >> (slot % booksPerCostWord * bitsPerBookCost)))
}

func escapeTupleCost(values []int) (cost int) {
	shape := spectralBookShapes[encoderEscapeBook]
	limit := shape.largestMagnitude()
	lengths := &encoderEscapeCosts
	for i := 0; i < len(values); i += 2 {
		a, b := quantizedMagnitude(values[i]), quantizedMagnitude(values[i+1])
		cost += int(lengths[min(a, limit)*shape.radix+min(b, limit)])
		if a >= limit {
			cost += escapeBitCount(a)
		}
		if b >= limit {
			cost += escapeBitCount(b)
		}
	}
	return cost
}

func escapeBitCount(magnitude int) int {
	// exp magnitude bits, exp-4 prefix ones, and one terminating zero.
	exp := bits.Len(uint(magnitude)) - 1
	return 2*exp - 3
}

func quantizedMagnitude(q int) int {
	if q < 0 {
		return -q
	}
	return q
}

func encodeTuples(w *encoderBits, book int, values []int) {
	shape := spectralBookShapes[book]
	limit := shape.largestMagnitude()
	for i := 0; i < len(values); i += shape.width {
		tuple := values[i : i+shape.width]
		symbol, signs, signCount := 0, uint32(0), 0
		for _, q := range tuple {
			if shape.bias != 0 {
				symbol = symbol*shape.radix + q + shape.bias
				continue
			}
			magnitude := quantizedMagnitude(q)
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
		w.put(word, wordBits)
		w.put(signs, signCount)
		if book != 11 {
			continue
		}
		for _, q := range tuple {
			q = quantizedMagnitude(q)
			if q < 16 {
				continue
			}
			exp := bits.Len(uint(q)) - 1
			prefix := exp - 4
			w.put(((1<<prefix)-1)<<1, prefix+1)
			w.put(uint32(q^(1<<exp)), exp)
		}
	}
}
