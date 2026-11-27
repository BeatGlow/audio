package mp3

// l3Reorder mirrors upstream L3_reorder (minimp3.h:995-1010):
// de-interleaves a mixed/short block's three interleaved subwindow
// sequences (window 0, window 1, window 2 samples grouped by window
// rather than by frequency) back into per-window contiguous order.
//
// grbuf holds the short-block region. Reject a scalefactor layout that
// does not cover that region exactly.
func l3Reorder(grbuf, scratch []float32, gr *grInfo) bool {
	nLong, nShort := int(gr.nLongSfb), int(gr.nShortSfb)
	if nLong+nShort > len(gr.sfbTab) || nShort%3 != 0 || len(scratch) < len(grbuf) {
		return false
	}
	sfb := gr.sfbTab[nLong : nLong+nShort]
	offset := 0
	for i := 0; i < len(sfb); i += 3 {
		width := int(sfb[i])
		end := offset + 3*width
		if width == 0 || end > len(grbuf) {
			return false
		}
		src, dst := grbuf[offset:end], scratch[offset:end]
		for j := range width {
			dst[3*j] = src[j]
			dst[3*j+1] = src[width+j]
			dst[3*j+2] = src[2*width+j]
		}
		offset = end
	}
	if offset != len(grbuf) {
		return false
	}
	copy(grbuf, scratch[:offset])
	return true
}
