package i32

var (
	fixedCoeffs1 = []int32{1, -1}
	fixedCoeffs2 = []int32{1, -2, 1}
	fixedCoeffs3 = []int32{1, -3, 3, -1}
	fixedCoeffs4 = []int32{1, -4, 6, -4, 1}
)

func addGo(dst, a, b []int32) {
	for i := range dst {
		dst[i] = a[i] + b[i]
	}
}

func subGo(dst, a, b []int32) {
	for i := range dst {
		dst[i] = a[i] - b[i]
	}
}

func midSideDecodeGo(left, right, mid, side []int32) {
	for i := range left {
		// The encoder's mid = (l+r)>>1 dropped the low bit of l+r. Because l+r
		// and l-r have the same parity, side&1 restores it.
		sum := (mid[i] << 1) | (side[i] & 1)
		left[i] = (sum + side[i]) >> 1
		right[i] = (sum - side[i]) >> 1
	}
}

// cumsumGo is the in-place inclusive prefix sum (cumulative sum): a[i] becomes
// a[0]+...+a[i], with a[0] left unchanged. It is the building block the
// SIMD-accelerated Restore kernels compose: the order-K fixed predictor is the
// K-th forward difference, so its inverse is K cumulative-sum passes. int32
// arithmetic wraps, matching the SIMD kernels.
func cumsumGo(a []int32) {
	for i := 1; i < len(a); i++ {
		a[i] += a[i-1]
	}
}

// minMaxGo returns the smallest and largest int32 in res via a single signed
// scan. res must be non-empty (the public MinMax guards the empty case); it is
// the bit-exact source of truth the SIMD MinMax kernels are validated against.
func minMaxGo(res []int32) (minVal, maxVal int32) {
	lo, hi := res[0], res[0]
	for _, r := range res[1:] {
		if r < lo {
			lo = r
		}
		if r > hi {
			hi = r
		}
	}
	return lo, hi
}

// lpcRestoreGo is the exact inverse of lpcResidualEncodeGo: it reconstructs the
// samples from the [order warm-up | residual] layout via the serial recurrence
//
//	out[i] = residual[i] + T((Σ_j coeffs[j]*out[i-1-j]) >> shift)
//
// Each out[i] depends on the order previously reconstructed outputs, so unlike
// the encode FIR this cannot be vectorized across i. out and residual are the
// caller-clamped equal-length slices and may be the same slice (exact aliasing,
// which the in-place decode path relies on): out[i] is written only after
// residual[i] is read at step i, and the recurrence otherwise reads only
// already-written outputs. Partial overlap is not supported.
//
// Orders 1..maxScalarRestoreOrder (per architecture) take the specialized
// kernels in lpc_small.go instead; this is the reference they are tested
// against.
func lpcRestoreGo[T lpcSample](out, residual []T, coeffs []int32, shift uint) {
	order := len(coeffs)
	w := min(order, len(out))
	copy(out[:w], residual[:w])
	for i := order; i < len(out); i++ {
		var acc int64
		for j, c := range coeffs {
			acc += int64(c) * int64(out[i-1-j])
		}
		out[i] = residual[i] + T(acc>>shift)
	}
}
