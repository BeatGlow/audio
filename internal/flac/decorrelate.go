package flac

// The wide path uses 64-bit intermediates. Each computes a derived channel in
// int64, tests it against [-2^(bps-1), 2^(bps-1)) and only then narrows it to
// int32, because the narrowing alone could wrap an out-of-range value back into
// range. They return false when any derived sample is out of range, in which case
// the contents of outL and outR are unspecified. The channel that is a subframe
// itself (left in left/side, right in right/side) was range-checked as a subframe.

func decorrelateLeftSide64(left, side []int64, outL, outR []int32, bps int) bool {
	lim := int64(1) << uint(bps-1)
	bad := false
	for i := range left {
		r := left[i] - side[i]
		bad = bad || r < -lim || r >= lim
		outL[i] = int32(left[i])
		outR[i] = int32(r)
	}
	return !bad
}

func decorrelateRightSide64(side, right []int64, outL, outR []int32, bps int) bool {
	lim := int64(1) << uint(bps-1)
	bad := false
	for i := range right {
		l := right[i] + side[i]
		bad = bad || l < -lim || l >= lim
		outL[i] = int32(l)
		outR[i] = int32(right[i])
	}
	return !bad
}

func decorrelateMidSide64(mid, side []int64, outL, outR []int32, bps int) bool {
	lim := int64(1) << uint(bps-1)
	bad := false
	for i := range mid {
		m := (mid[i] << 1) | (side[i] & 1)
		l := (m + side[i]) >> 1
		r := (m - side[i]) >> 1
		bad = bad || l < -lim || l >= lim || r < -lim || r >= lim
		outL[i] = int32(l)
		outR[i] = int32(r)
	}
	return !bad
}
