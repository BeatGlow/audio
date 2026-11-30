package aaclc

type codeword struct {
	code uint32
	bits int
}

const prefixBits = 8

type huffmanPrefix struct {
	node  int16
	width uint8
}

type codebook struct {
	words    []codeword
	tree     [][2]int16
	prefixes [1 << prefixBits]huffmanPrefix
}

func makeCodebook(words []codeword) codebook {
	tree := make([][2]int16, 1, len(words)-1)
	for symbol, word := range words {
		node := 0
		for shift := word.bits - 1; shift >= 0; shift-- {
			next := word.code >> shift & 1
			if shift == 0 {
				tree[node][next] = -int16(symbol + 1)
				break
			}
			if tree[node][next] == 0 {
				tree[node][next] = int16(len(tree))
				tree = append(tree, [2]int16{})
			}
			node = int(tree[node][next])
		}
	}
	book := codebook{words: words, tree: tree}
	for prefix := range book.prefixes {
		var node int16
		for width := 1; width <= prefixBits; width++ {
			node = tree[node][prefix>>(prefixBits-width)&1]
			if node <= 0 || width == prefixBits {
				book.prefixes[prefix] = huffmanPrefix{node: node, width: uint8(width)}
				break
			}
		}
	}
	return book
}

var scaleFactorBook = makeCodebook(scaleFactorWords[:])

var spectralBooks = [...]codebook{
	{}, makeCodebook(spectral1Words[:]), makeCodebook(spectral2Words[:]),
	makeCodebook(spectral3Words[:]), makeCodebook(spectral4Words[:]),
	makeCodebook(spectral5Words[:]), makeCodebook(spectral6Words[:]),
	makeCodebook(spectral7Words[:]), makeCodebook(spectral8Words[:]),
	makeCodebook(spectral9Words[:]), makeCodebook(spectral10Words[:]),
	makeCodebook(spectral11Words[:]),
}

func scaleFactorCode(delta int) (code uint32, bits int) {
	word := scaleFactorBook.words[delta+60]
	return word.code, word.bits
}

func spectralCode(book, symbol int) (code uint32, bits int) {
	word := spectralBooks[book].words[symbol]
	return word.code, word.bits
}

func (book *codebook) read(b *bitReader) int {
	if b.err != nil {
		return 0
	}
	node := 0
	// Read most codes in one lookup. Long codes resume from the recorded
	// tree node. At the end of the packet, walk only the available bits.
	if head, ok := b.peekByte(); ok {
		prefix := book.prefixes[head]
		b.pos += int(prefix.width)
		node = int(prefix.node)
		switch {
		case node < 0:
			return -node - 1
		case node == 0:
			b.err = errInvalidCodeword
			return 0
		}
	}
	for b.err == nil {
		node = int(book.tree[node][b.read(1)])
		switch {
		case node < 0:
			return -node - 1
		case node == 0:
			if b.err == nil {
				b.err = errInvalidCodeword
			}
		}
	}
	return 0
}

type spectralBookShape struct {
	width, radix, bias int
}

func (s spectralBookShape) largestMagnitude() int { return s.radix - s.bias - 1 }

// ISO/IEC 14496-3, Table 4.95. Book 11 uses 16 as the escape indicator.
var spectralBookShapes = [...]spectralBookShape{
	{},
	{width: 4, radix: 3, bias: 1},
	{width: 4, radix: 3, bias: 1},
	{width: 4, radix: 3},
	{width: 4, radix: 3},
	{width: 2, radix: 9, bias: 4},
	{width: 2, radix: 9, bias: 4},
	{width: 2, radix: 8},
	{width: 2, radix: 8},
	{width: 2, radix: 13},
	{width: 2, radix: 13},
	{width: 2, radix: 17},
}

// AAC's spectral codebooks index tuples in lexicographic order. Unsigned
// books carry the signs first, followed by any escape magnitudes.
func readTuple(b *bitReader, bookID int) (values [4]int, width int) {
	symbol := spectralBooks[bookID].read(b)
	shape := spectralBookShapes[bookID]
	width = shape.width
	for i := width - 1; i >= 0; i-- {
		values[i] = symbol%shape.radix - shape.bias
		symbol /= shape.radix
	}
	if shape.bias != 0 {
		return values, width
	}
	var negative [4]bool
	for i, value := range values[:width] {
		negative[i] = value != 0 && b.read(1) != 0
	}
	for i, value := range values[:width] {
		if bookID == 11 && value == 16 {
			length := 4
			for b.read(1) != 0 {
				length++
				if length > 12 {
					b.err = errInvalidCodeword
					return values, width
				}
			}
			value = 1<<length | b.read(length)
		}
		if negative[i] {
			value = -value
		}
		values[i] = value
	}
	return values, width
}
