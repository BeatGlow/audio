//go:build (amd64 || arm64) && !purego

package pcm

import "unsafe"

// unpackKernel wraps a vector unpack kernel that takes whole blocks of 16
// samples. A kernel that reads past the samples needs slack bytes after the
// last block. The Go form converts what is left.
func unpackKernel(k func(dst *int32, src *byte, n int), width, slack int, tail func([]int32, []byte)) func([]int32, []byte) {
	return func(dst []int32, src []byte) {
		n := 0
		if len(src) >= slack {
			n = min(len(dst), (len(src)-slack)/width) &^ 15
		}
		if n > 0 {
			k(&dst[0], &src[0], n)
		}
		tail(dst[n:], src[width*n:])
	}
}

// packKernel is the same for a pack kernel. A kernel that writes past the
// samples needs slack bytes after the last block.
func packKernel(k func(dst *byte, src *int32, n int, shift uint), width, slack int, tail func([]byte, []int32, uint)) func([]byte, []int32, uint) {
	return func(dst []byte, src []int32, shift uint) {
		n := 0
		if len(dst) >= slack {
			n = min(len(src), (len(dst)-slack)/width) &^ 15
		}
		if n > 0 {
			k(&dst[0], &src[0], n, shift)
		}
		tail(dst[width*n:], src[n:], shift)
	}
}

// splitKernel wraps a stereo split kernel that takes whole blocks of 16 pairs.
func splitKernel(k func(left, right, src *int32, n int)) func(left, right, src []int32) {
	return func(left, right, src []int32) {
		n := min(len(left), len(src)/2) &^ 15
		if n > 0 {
			k(&left[0], &right[0], &src[0], n)
		}
		goDeinterleave2(left[n:], right[n:], src[2*n:])
	}
}

// joinKernel wraps a stereo join kernel that takes whole blocks of 16 pairs.
func joinKernel(k func(dst, left, right *int32, n int)) func(dst, left, right []int32) {
	return func(dst, left, right []int32) {
		n := min(len(left), len(dst)/2) &^ 15
		if n > 0 {
			k(&dst[0], &left[0], &right[0], n)
		}
		goInterleave2(dst[2*n:], left[n:], right[n:])
	}
}

// gatherKernel wraps a strided load kernel that takes whole blocks of eight.
func gatherKernel(k func(dst, src *int32, stride, n int)) func(dst, src []int32, stride int) {
	return func(dst, src []int32, stride int) {
		n := len(dst) &^ 7
		if n > 0 {
			k(&dst[0], &src[0], stride, n)
		}
		goGather(dst[n:], src[min(n*stride, len(src)):], stride)
	}
}

// scatterKernel wraps a strided store kernel that takes whole blocks of eight.
func scatterKernel(k func(dst, src *int32, stride, n int)) func(dst, src []int32, stride int) {
	return func(dst, src []int32, stride int) {
		n := len(src) &^ 7
		if n > 0 {
			k(&dst[0], &src[0], stride, n)
		}
		goScatter(dst[min(n*stride, len(dst)):], src[n:], stride)
	}
}

// unpack32LECopy converts little-endian 32-bit samples. The host is little
// endian, so the bytes already are the samples.
func unpack32LECopy(dst []int32, src []byte) {
	if len(dst) > 0 {
		copy(unsafe.Slice((*byte)(unsafe.Pointer(&dst[0])), 4*len(dst)), src)
	}
}
