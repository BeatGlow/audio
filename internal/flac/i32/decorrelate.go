package i32

// Add writes dst[i] = a[i] + b[i] for i in [0, n), n = min(len(dst), len(a),
// len(b)). It reconstructs the left channel in FLAC RIGHT_SIDE decode:
// Add(left, right, side). dst may be exactly a or b.
func Add(dst, a, b []int32) {
	n := min(len(dst), len(a), len(b))
	if n == 0 {
		return
	}
	addI32(dst[:n], a[:n], b[:n])
}

// Sub writes dst[i] = a[i] - b[i] for i in [0, n), n = min(len(dst), len(a),
// len(b)). It computes the FLAC side channel (Sub(side, left, right)) and
// reconstructs the right channel in LEFT_SIDE decode (Sub(right, left, side)).
// dst may be exactly a or b.
func Sub(dst, a, b []int32) {
	n := min(len(dst), len(a), len(b))
	if n == 0 {
		return
	}
	subI32(dst[:n], a[:n], b[:n])
}

// MidSideDecode inverts MidSideEncode, reconstructing the original channels:
//
//	sum      = (mid[i] << 1) | (side[i] & 1)
//	left[i]  = (sum + side[i]) >> 1
//	right[i] = (sum - side[i]) >> 1
//
// The parity bit (side[i] & 1) restores the low bit of left+right that the
// encoder's >>1 discarded. The sum and difference share parity.
// For in-place decoding, left may be mid and right may be side.
func MidSideDecode(left, right, mid, side []int32) {
	n := min(len(left), len(right), len(mid), len(side))
	if n == 0 {
		return
	}
	midSideDecodeI32(left[:n], right[:n], mid[:n], side[:n])
}
