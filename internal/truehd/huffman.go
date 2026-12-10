// BeatGlow port from truehdd's truehd crate. See LICENSE.md.

package truehd

// The three TrueHD residual tables each branch to short nonnegative
// codes or to mirrored unary codes. The deepest negative code requires
// a set final bit, while both deepest positive codes have the same value.
func readHuffman(r *bitReader, table int) (int, bool) {
	if r.Read(1) != 0 {
		return int(r.Read(3 - table)), r.Err == nil
	}
	positive := r.Read(1) != 0
	for zeroes := 0; zeroes < 7; zeroes++ {
		bit := r.Read(1)
		if bit == 0 && zeroes < 6 {
			continue
		}
		if positive {
			return (1 << (3 - table)) + zeroes, r.Err == nil
		}
		return -1 - zeroes, r.Err == nil && bit != 0
	}
	return 0, false
}
