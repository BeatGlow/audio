package dts

import "fmt"

type coreHuffmanCode struct {
	bits uint8
	word uint32
}

// ETSI TS 102 114 Annex D.5.6, tables A12 through E12, in ABITS order.
var coreAllocationBooks = [5][12]coreHuffmanCode{
	{{1, 0}, {2, 2}, {3, 6}, {4, 14}, {5, 30}, {6, 62}, {8, 255}, {8, 254}, {9, 507}, {9, 506}, {9, 505}, {9, 504}},
	{{1, 1}, {2, 0}, {3, 2}, {5, 15}, {5, 12}, {6, 29}, {7, 57}, {7, 56}, {7, 55}, {7, 54}, {7, 53}, {7, 52}},
	{{2, 0}, {3, 7}, {3, 5}, {3, 4}, {3, 2}, {4, 13}, {4, 12}, {4, 6}, {5, 15}, {6, 29}, {7, 57}, {7, 56}},
	{{2, 3}, {2, 2}, {2, 0}, {3, 2}, {4, 6}, {5, 14}, {6, 30}, {7, 62}, {8, 126}, {9, 254}, {10, 511}, {10, 510}},
	{{1, 1}, {2, 0}, {3, 2}, {4, 6}, {5, 14}, {7, 63}, {7, 61}, {8, 124}, {8, 121}, {8, 120}, {9, 251}, {9, 250}},
}

var coreAllocationTrees = makeCoreAllocationTrees()

func makeCoreAllocationTrees() (trees [5][12][2]int16) {
	for book := range trees {
		buildCoreHuffmanTree(trees[book][:], coreAllocationBooks[book][:])
	}
	return trees
}

func readCoreAllocation(r *bitReader, book uint32) (int, error) {
	if book >= 5 {
		return int(r.read(int(book) - 1)), r.err
	}
	leaf := readCoreHuffmanLeaf(r, coreAllocationTrees[book][:])
	if r.err != nil {
		return 0, r.err
	}
	if leaf == 0 {
		return 0, fmt.Errorf("%w: DTS Core bit-allocation codeword", ErrInvalid)
	}
	return -int(leaf), nil
}

// Each edge points to another node or a negative leaf. A leaf stores
// -1 minus its codebook index. An unused edge contains zero.
func buildCoreHuffmanTree(tree [][2]int16, book []coreHuffmanCode) {
	next := int16(1)
	for symbol, code := range book {
		node := int16(0)
		for bit := int(code.bits) - 1; bit > 0; bit-- {
			branch := code.word >> bit & 1
			if tree[node][branch] == 0 {
				tree[node][branch] = next
				next++
			}
			node = tree[node][branch]
		}
		tree[node][code.word&1] = -int16(symbol) - 1
	}
}

func readCoreHuffmanLeaf(r *bitReader, tree [][2]int16) int16 {
	var node int16
	for {
		node = tree[node][r.read(1)]
		if r.err != nil || node <= 0 {
			return node
		}
	}
}
