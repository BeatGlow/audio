//go:build arm64 && !purego

package i32

import "github.com/BeatGlow/audio/internal/cpu"

const minNEONElements = 4

var hasNEON = cpu.HasNEON()

const minNEONRestoreOrder = 6
const maxScalarRestoreOrder = 5
const maxScalarRestoreOrderNarrow = 12

func addI32(dst, a, b []int32) {
	if hasNEON && len(dst) >= minNEONElements {
		addNEON(dst, a, b)
		return
	}
	addGo(dst, a, b)
}

func subI32(dst, a, b []int32) {
	if hasNEON && len(dst) >= minNEONElements {
		subNEON(dst, a, b)
		return
	}
	subGo(dst, a, b)
}

func midSideDecodeI32(left, right, mid, side []int32) {
	if hasNEON && len(left) >= minNEONElements {
		midSideDecodeNEON(left, right, mid, side)
		return
	}
	midSideDecodeGo(left, right, mid, side)
}

func cumsumI32(a []int32) {
	if hasNEON && len(a) >= minNEONElements {
		cumsumNEON(a)
		return
	}
	cumsumGo(a)
}

func lpcRestoreI32(out, residual, coeffs []int32, shift uint) {
	order := len(coeffs)
	if hasNEON && order >= minNEONRestoreOrder && order <= maxLPCRestoreOrder && len(out)-order >= 1 {
		// The kernel dots the ascending window with the coefficients reversed,
		// so reverse once into a stack array (no heap alloc; the array does not
		// escape through the //go:noescape kernel).
		var rc [maxLPCRestoreOrder]int32
		for k := range order {
			rc[k] = coeffs[order-1-k]
		}
		lpcRestoreNEON(out, residual, rc[:order], shift)
		return
	}
	// Without NEON LPCRestore still wants the specialized kernels for every
	// order that has one; lpcRestoreScalar falls back to lpcRestoreGo above them.
	lpcRestoreScalar(out, residual, coeffs, shift)
}

// minMaxI32 dispatches the signed int32 min/max reduction. The NEON kernel does
// the reduction in 4-wide SMIN/SMAX lanes with a single-instruction SMINV/SMAXV
// across-vector fold and a scalar tail, so it gates on NEON and at least one full
// 4-element block; shorter slices use the pure-Go reference. res is non-empty
// (the public MinMax guards the empty case).
func minMaxI32(res []int32) (minVal, maxVal int32) {
	if hasNEON && len(res) >= minNEONElements {
		return minMaxNEON(res)
	}
	return minMaxGo(res)
}

//go:noescape
func addNEON(dst, a, b []int32)

//go:noescape
func subNEON(dst, a, b []int32)

//go:noescape
func midSideDecodeNEON(left, right, mid, side []int32)

//go:noescape
func cumsumNEON(a []int32)

//go:noescape
func lpcRestoreNEON(out, residual, rcoeffs []int32, shift uint)

//go:noescape
func minMaxNEON(res []int32) (minVal, maxVal int32)
