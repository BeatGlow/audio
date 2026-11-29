//go:build amd64 && !purego

package i32

import "github.com/BeatGlow/audio/internal/cpu"

const minAVXElements = 8

var hasAVX2 = cpu.HasAVX2()

const minLPCRestoreOrder = 8
const maxScalarRestoreOrder = 10
const maxScalarRestoreOrderNarrow = 7

func addI32(dst, a, b []int32) {
	if hasAVX2 && len(dst) >= minAVXElements {
		addAVX2(dst, a, b)
		return
	}
	addGo(dst, a, b)
}

func subI32(dst, a, b []int32) {
	if hasAVX2 && len(dst) >= minAVXElements {
		subAVX2(dst, a, b)
		return
	}
	subGo(dst, a, b)
}

func midSideDecodeI32(left, right, mid, side []int32) {
	if hasAVX2 && len(left) >= minAVXElements {
		midSideDecodeAVX2(left, right, mid, side)
		return
	}
	midSideDecodeGo(left, right, mid, side)
}

func cumsumI32(a []int32) {
	if hasAVX2 && len(a) >= minAVXElements {
		cumsumAVX2(a)
		return
	}
	cumsumGo(a)
}

// lpcRestoreI32 dispatches the quantized-LPC decode recurrence. Each output
// feeds the next prediction, so the kernel vectorizes only the per-output tap
// dot product and pays off only once the order is large enough to amortize the
// horizontal reduction; below that LPCRestore uses the specialized scalar kernels.
func lpcRestoreI32(out, residual, coeffs []int32, shift uint) {
	order := len(coeffs)
	if hasAVX2 && order >= minLPCRestoreOrder && order <= maxLPCRestoreOrder && len(out)-order >= 1 {
		// The kernel dots the ascending window out[i-order..i-1] with the
		// coefficients reversed, so it lines up two contiguous loads. Reverse
		// once into a stack array (no heap alloc; the array does not escape
		// through the //go:noescape kernel).
		var rc [maxLPCRestoreOrder]int32
		for k := range order {
			rc[k] = coeffs[order-1-k]
		}
		lpcRestoreAVX2(out, residual, rc[:order], shift)
		return
	}
	lpcRestoreGo(out, residual, coeffs, shift)
}

// minMaxI32 dispatches the signed int32 min/max reduction. The AVX2 kernel does
// the reduction in 8-wide VPMINSD/VPMAXSD lanes with a scalar tail, so it gates
// on AVX2 and at least one full 8-element block; shorter slices use the pure-Go
// reference. res is non-empty (the public MinMax guards the empty case).
func minMaxI32(res []int32) (minVal, maxVal int32) {
	if hasAVX2 && len(res) >= minAVXElements {
		return minMaxAVX2(res)
	}
	return minMaxGo(res)
}

//go:noescape
func addAVX2(dst, a, b []int32)

//go:noescape
func subAVX2(dst, a, b []int32)

//go:noescape
func midSideDecodeAVX2(left, right, mid, side []int32)

//go:noescape
func cumsumAVX2(a []int32)

//go:noescape
func lpcRestoreAVX2(out, residual, rcoeffs []int32, shift uint)

//go:noescape
func minMaxAVX2(res []int32) (minVal, maxVal int32)
