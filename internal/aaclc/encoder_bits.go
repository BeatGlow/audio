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

// A tuple's symbol determines both its codeword length and how many sign bits
// an unsigned book needs. Book 11's escape magnitude bits are counted separately.
var encoderBookCosts = func() (costs [len(spectralBooks)][]uint8) {
	for book, shape := range spectralBookShapes {
		words := spectralBooks[book].words
		costs[book] = make([]uint8, len(words))
		for symbol, word := range words {
			cost := word.bits
			if shape.bias == 0 {
				for digits := symbol; digits != 0; digits /= shape.radix {
					if digits%shape.radix != 0 {
						cost++
					}
				}
			}
			costs[book][symbol] = uint8(cost)
		}
	}
	return costs
}()

func bestEncoderBook(values []int, peak int) (best, cost int) {
	const escapeBook = 11
	best, cost = escapeBook, escapeTupleCost(values)
	// Adjacent books 1 and 2, 3 and 4, and so on share the same tuple
	// indexing. Evaluate each pair in one pass and preserve tie order.
	for book := 1; book < escapeBook; book += 2 {
		shape := spectralBookShapes[book]
		if shape.largestMagnitude() < peak {
			continue
		}
		low, high := pairedTupleCosts(shape, values, encoderBookCosts[book], encoderBookCosts[book+1])
		if low < cost {
			best, cost = book, low
		}
		if high < cost {
			best, cost = book+1, high
		}
	}
	return best, cost
}

func pairedTupleCosts(shape spectralBookShape, values []int, low, high []uint8) (first, second int) {
	for i := 0; i < len(values); i += shape.width {
		symbol := 0
		for _, q := range values[i : i+shape.width] {
			if shape.bias == 0 {
				q = quantizedMagnitude(q)
			}
			symbol = symbol*shape.radix + q + shape.bias
		}
		first += int(low[symbol])
		second += int(high[symbol])
	}
	return first, second
}

func escapeTupleCost(values []int) (cost int) {
	const escapeBook = 11
	shape := spectralBookShapes[escapeBook]
	limit := shape.largestMagnitude()
	lengths := encoderBookCosts[escapeBook]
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
