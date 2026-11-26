//go:build (!arm64 && !amd64) || purego

package i32

func addI32(dst, a, b []int32) { addGo(dst, a, b) }

func subI32(dst, a, b []int32) { subGo(dst, a, b) }

func midSideDecodeI32(left, right, mid, side []int32) { midSideDecodeGo(left, right, mid, side) }

func cumsumI32(a []int32) { cumsumGo(a) }

func lpcRestoreI32(out, residual, coeffs []int32, shift uint) {
	lpcRestoreGo(out, residual, coeffs, shift)
}

func minMaxI32(res []int32) (minVal, maxVal int32) { return minMaxGo(res) }
