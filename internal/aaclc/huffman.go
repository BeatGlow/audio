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
	head, ok := b.peekByte()
	return book.readFromPrefix(b, head, ok)
}

func (book *codebook) readFromPrefix(b *bitReader, head byte, ok bool) int {
	node := 0
	// Read most codes in one lookup. Long codes resume from the recorded
	// tree node. At the end of the packet, walk only the available bits.
	if ok {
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

type tuplePrefix struct {
	values [4]int8
	bits   uint8
}

// Short codewords and their sign bits can fit in the same eight-bit
// lookup. Longer suffixes and escape magnitudes use the regular walk.
var tuplePrefixes = func() [len(spectralBooks)][1 << prefixBits]tuplePrefix {
	var tables [len(spectralBooks)][1 << prefixBits]tuplePrefix
	for id := 1; id < len(tables); id++ {
		shape := spectralBookShapes[id]
		for head, prefix := range spectralBooks[id].prefixes {
			if prefix.node >= 0 {
				continue
			}
			symbol := -int(prefix.node) - 1
			length := prefix.width
			if suffixes := spectralSuffixes[id]; suffixes != nil {
				suffix := suffixes[symbol]
				if suffix.escapes != 0 {
					continue
				}
				length += suffix.signs
			}
			if length > prefixBits {
				continue
			}
			signs := head >> (prefixBits - length)
			entry := tuplePrefix{bits: length}
			for i := shape.width - 1; i >= 0; i-- {
				value := symbol%shape.radix - shape.bias
				symbol /= shape.radix
				if value != 0 && shape.bias == 0 {
					if signs&1 != 0 {
						value = -value
					}
					signs >>= 1
				}
				entry.values[i] = int8(value)
			}
			tables[id][head] = entry
		}
	}
	return tables
}()

// AAC's spectral codebooks index tuples in lexicographic order. Unsigned
// books carry the signs first, followed by any escape magnitudes.
func readTuple(b *bitReader, bookID int) (values [4]int, width int) {
	shape := spectralBookShapes[bookID]
	width = shape.width
	head, ok := b.peekByte()
	if ok {
		prefix := tuplePrefixes[bookID][head]
		if prefix.bits != 0 {
			b.pos += int(prefix.bits)
			v := prefix.values
			return [4]int{int(v[0]), int(v[1]), int(v[2]), int(v[3])}, width
		}
	}
	symbol := spectralBooks[bookID].readFromPrefix(b, head, ok)
	index := symbol
	for i := width - 1; i >= 0; i-- {
		values[i] = index%shape.radix - shape.bias
		index /= shape.radix
	}
	if shape.bias != 0 {
		return values, width
	}
	signCount := int(spectralSuffixes[bookID][symbol].signs)
	if signCount == 0 {
		return values, width
	}
	signs := b.read(signCount)
	for i, value := range values[:width] {
		if value == 0 {
			continue
		}
		signCount--
		if bookID == 11 && value == 16 {
			value = readEscape(b)
		}
		if signs>>signCount&1 != 0 {
			value = -value
		}
		values[i] = value
	}
	return values, width
}

func readEscape(b *bitReader) int {
	length := 4
	for b.read(1) != 0 {
		length++
		if length > 12 {
			b.err = errInvalidCodeword
			return 0
		}
	}
	return 1<<length | b.read(length)
}

type spectralSuffix struct {
	signs, escapes uint8
}

// An SBR probe needs to consume the suffix of each codeword. The Huffman
// symbol determines the number of sign bits and escape magnitudes.
var spectralSuffixes = func() [len(spectralBooks)][]spectralSuffix {
	var suffixes [len(spectralBooks)][]spectralSuffix
	for id := 1; id < len(suffixes); id++ {
		shape := spectralBookShapes[id]
		if shape.bias != 0 {
			continue
		}
		suffixes[id] = make([]spectralSuffix, len(spectralBooks[id].words))
		for symbol := range suffixes[id] {
			index := symbol
			var suffix spectralSuffix
			for range shape.width {
				value := index % shape.radix
				index /= shape.radix
				if value != 0 {
					suffix.signs++
				}
				if id == 11 && value == 16 {
					suffix.escapes++
				}
			}
			suffixes[id][symbol] = suffix
		}
	}
	return suffixes
}()

func skipTuple(b *bitReader, bookID int) {
	symbol := spectralBooks[bookID].read(b)
	suffixes := spectralSuffixes[bookID]
	if suffixes == nil {
		return
	}
	suffix := suffixes[symbol]
	b.skip(int(suffix.signs))
	for range suffix.escapes {
		readEscape(b)
	}
}
