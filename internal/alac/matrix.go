package alac

// RestoreStereo undoes ALAC's stereo decorrelation and reattaches low bits.
// When lowBits is present, it contains a left/right pair per frame.
func RestoreStereo(left, right []int32, depth uint8, shift, weight int32, lowBits []uint16, lowBytes int) {
	if weight != 0 {
		for i, side := range right[:len(left)] {
			l, r := unmixPair(int64(left[i]), int64(side), int(shift), int64(weight))
			left[i], right[i] = int32(l), int32(r)
		}
	}
	for i := range left {
		if lowBytes != 0 {
			left[i] = left[i]<<(lowBytes*8) | int32(lowBits[2*i])
			right[i] = right[i]<<(lowBytes*8) | int32(lowBits[2*i+1])
		}
		left[i] = int32(signed(uint64(left[i]), int(depth)))
		right[i] = int32(signed(uint64(right[i]), int(depth)))
	}
}

func unmixPair(mid, side int64, shift int, weight int64) (left, right int64) {
	left = mid + side - (weight * side >> shift)
	return left, left - side
}
