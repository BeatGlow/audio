package heaac

// sbrHuffman stores the binary prefix tree for an ISO codebook. Positive
// entries give the next node. Leaves store the symbol biased by -64.
type sbrHuffman struct {
	tree [][2]int8
}

func (h *sbrHuffman) decode(b *bitr) (int, error) {
	for node := 0; node < len(h.tree); {
		branch := b.u(1)
		if b.err != nil {
			return 0, b.err
		}
		child := int(h.tree[node][branch])
		if child <= 0 {
			return child + 64, nil
		}
		node = child
	}
	return 0, errSBR
}
