// BeatGlow port from truehdd's truehd crate. See LICENSE.md and UPSTREAM.md.

package truehd

// The three TrueHD residual tables each branch to short nonnegative
// codes or to mirrored unary codes. The deepest negative code requires
// a set final bit, while both deepest positive codes have the same value.
func readHuffman(r *bitReader, table int) (int, bool) {
	if r.read(1) != 0 {
		return int(r.read(3 - table)), !r.short
	}
	positive := r.read(1) != 0
	for zeroes := 0; zeroes < 7; zeroes++ {
		bit := r.read(1)
		if bit == 0 && zeroes < 6 {
			continue
		}
		if positive {
			return (1 << (3 - table)) + zeroes, !r.short
		}
		return -1 - zeroes, !r.short && bit != 0
	}
	return 0, false
}
