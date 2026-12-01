package heaac

import "github.com/BeatGlow/audio/codec/aac/config"

// sbrHuffman stores the binary prefix tree for an ISO codebook. Positive
// entries give the next node. Leaves store the symbol biased by -64.
type sbrHuffman struct {
	tree [][2]int8
}

func (h *sbrHuffman) decode(b *config.Bits) (int, error) {
	for node := 0; node < len(h.tree); {
		branch := b.Uint(1)
		if b.Err != nil {
			return 0, b.Err
		}
		child := int(h.tree[node][branch])
		if child <= 0 {
			return child + 64, nil
		}
		node = child
	}
	return 0, errSBR
}
