package alac

import "encoding/binary"

// ReadVerbatim reads one or two channels of uncompressed signed samples.
// The caller verifies that the complete element fits in the packet. The
// padded tail permits a full word load at the last sample.
func ReadVerbatim(bits *BitBuffer, left, right []int32, depth uint32) {
	input := bits.Buf[bits.Pos:]
	position := bits.BitIdx
	signShift := 32 - depth
	if right == nil {
		for i := range left {
			word := binary.BigEndian.Uint64(input[position/8:]) << (position & 7)
			left[i] = int32(word>>32) >> signShift
			position += depth
		}
		bits.Advance(uint32(len(left)) * depth)
		return
	}
	right = right[:len(left)]
	widePair := depth == 32 && position != 0
	for i := range left {
		word := binary.BigEndian.Uint64(input[position/8:]) << (position & 7)
		left[i] = int32(word>>32) >> signShift
		// A 32-bit stereo pair may cross the word when unaligned. Load
		// the right sample separately so its low bits are present.
		if widePair {
			next := binary.BigEndian.Uint64(input[position/8+4:]) << (position & 7)
			right[i] = int32(next >> 32)
		} else {
			right[i] = int32(word>>signShift) >> signShift
		}
		position += 2 * depth
	}
	bits.Advance(uint32(len(left)) * 2 * depth)
}
