package mp3

import (
	"fmt"

	"github.com/BeatGlow/audio/internal/bits"
)

type mpeg1HuffmanWord struct {
	bits   uint16
	length uint8
}

type mpeg1HuffmanNode struct {
	child  [2]uint16
	symbol int16 // Negative for internal nodes.
}

type mpeg1HuffmanBook struct {
	nodes  []mpeg1HuffmanNode
	words  []mpeg1HuffmanWord
	prefix *[256]uint16
	width  int
}

func newMPEG1HuffmanBook(width int, words []mpeg1HuffmanWord) mpeg1HuffmanBook {
	nodes := []mpeg1HuffmanNode{{symbol: -1}}
	for symbol, word := range words {
		if word.length == 0 || int(word.bits) >= 1<<word.length {
			panic("invalid MPEG-1 Huffman word")
		}
		var node uint16
		for shift := int(word.length) - 1; shift >= 0; shift-- {
			if nodes[node].symbol >= 0 {
				panic("MPEG-1 Huffman word has a code prefix")
			}
			bit := word.bits >> shift & 1
			if nodes[node].child[bit] == 0 {
				nodes[node].child[bit] = uint16(len(nodes))
				nodes = append(nodes, mpeg1HuffmanNode{symbol: -1})
			}
			node = nodes[node].child[bit]
		}
		if nodes[node].symbol >= 0 || nodes[node].child != [2]uint16{} {
			panic("duplicate or prefix MPEG-1 Huffman word")
		}
		nodes[node].symbol = int16(symbol)
	}
	// Complete binary prefix trees have exactly 2*n-1 nodes.
	if len(nodes) != 2*len(words)-1 {
		panic("incomplete MPEG-1 Huffman book")
	}
	// Each prefix holds the symbol and its length, or the tree node to
	// continue from when a code needs more than eight bits.
	prefix := new([256]uint16)
	for bits := range prefix {
		var node uint16
		var length uint16
		for length < 8 && nodes[node].symbol < 0 {
			node = nodes[node].child[(bits>>(7-length))&1]
			length++
		}
		if symbol := nodes[node].symbol; symbol >= 0 {
			prefix[bits] = uint16(symbol)<<4 | length
		} else {
			prefix[bits] = node << 4
		}
	}
	return mpeg1HuffmanBook{nodes: nodes, words: words, prefix: prefix, width: width}
}

func (h mpeg1HuffmanBook) decode(b *bits.Reader) (int, bool) {
	var node uint16
	if peek, ok := b.Peek(8); ok {
		entry := h.prefix[peek]
		if length := entry & 15; length != 0 {
			b.Pos += int(length)
			return int(entry >> 4), true
		}
		b.Pos += 8
		node = entry >> 4
	}
	for h.nodes[node].symbol < 0 {
		bit := b.Read(1)
		if b.Err != nil {
			return 0, false
		}
		node = h.nodes[node].child[bit]
	}
	return int(h.nodes[node].symbol), true
}

// The two escape trees are shared by several book numbers with different
// extension widths, as prescribed in ISO/IEC 11172-3 Table B.7.
var mpeg1HuffmanLinbits = [32]int{
	16: 1, 2, 3, 4, 6, 8, 10, 13,
	24: 4, 5, 6, 7, 8, 9, 11, 13,
}

func mpeg1SignedMagnitude(b *bits.Reader, value, linbits int) (int, bool) {
	if value == 0 {
		return 0, true
	}
	if value == 15 {
		value += b.Int(linbits)
	}
	if b.Flag() {
		value = -value
	}
	return value, b.Err == nil
}

// decodeLayerIIIHuffman follows ISO/IEC 11172-3 sections 2.4.1.7 and
// 2.4.3.4.6, using the frame's scalefactor band boundaries.
func decodeLayerIIIHuffman(
	b *bits.Reader, g LayerIIIGranule, bands *layerIIIBandLimits, values *[576]int,
) error {
	region1End := mpeg1GranuleSamples
	var region0End int
	switch g.BlockType {
	case 2:
		region0End = 3 * bands.short[3]
	case 1, 3:
		region0End = bands.long[8]
	default:
		r0, r1 := int(g.Region0Count), int(g.Region1Count)
		region0End = bands.long[r0+1]
		region1End = bands.long[min(r0+r1+2, len(bands.long)-1)]
	}
	for i := 0; i < 2*g.BigValues; i += 2 {
		region := 0
		if i >= region1End {
			region = 2
		} else if i >= region0End {
			region = 1
		}
		table := int(g.TableSelect[region])
		if table == 0 {
			continue
		}
		if table == 4 || table == 14 {
			return fmt.Errorf("%w: reserved Huffman table %d", ErrCorruptStream, table)
		}
		base := table
		switch {
		case table >= 24:
			base = 24
		case table >= 16:
			base = 16
		}
		book := mpeg1HuffmanBooks[base]
		symbol, ok := book.decode(b)
		if !ok {
			return fmt.Errorf("%w: incomplete Huffman pair", ErrCorruptStream)
		}
		x, ok := mpeg1SignedMagnitude(b, symbol/book.width, mpeg1HuffmanLinbits[table])
		if !ok {
			return fmt.Errorf("%w: incomplete first Huffman value", ErrCorruptStream)
		}
		y, ok := mpeg1SignedMagnitude(b, symbol%book.width, mpeg1HuffmanLinbits[table])
		if !ok {
			return fmt.Errorf("%w: incomplete second Huffman value", ErrCorruptStream)
		}
		values[i], values[i+1] = x, y
	}
	for i := 2 * g.BigValues; i+4 <= len(values) && b.Pos < b.End; i += 4 {
		quad, ok := mpeg1Count1Books[g.Count1Table].decode(b)
		if !ok {
			b.Err = nil // A final, incomplete quadruple is stuffing.
			break
		}
		var signed [4]int
		for j := range signed {
			signed[j], ok = mpeg1SignedMagnitude(b, quad>>(3-j)&1, 0)
			if !ok {
				break
			}
		}
		if !ok {
			b.Err = nil // A final, incomplete quadruple is stuffing.
			break
		}
		copy(values[i:], signed[:])
	}
	return nil
}
