//go:build !purego && (amd64 || arm64)

package audio

import "unsafe"

// mixFloatVector mixes the longest prefix of dst that the vector kernel
// covers and returns its length. It handles float32 planes only.
func mixFloatVector[T Sample](dst []T, in *sourceRead[T], terms []channelTerm) int {
	var zero T
	if _, ok := any(zero).(float32); !ok || !haveMixVector || len(in.data) == 0 {
		return 0
	}
	n := len(dst) &^ 7
	if n == 0 {
		return 0
	}
	mixF32Vector((*float32)(unsafe.Pointer(unsafe.SliceData(dst))), n,
		(*float32)(unsafe.Pointer(unsafe.SliceData(in.data))), in.stride, unsafe.SliceData(terms), len(terms))
	return n
}

// mixSignedVector is mixFloatVector for int32 planes with a zero center.
func mixSignedVector[T Sample](dst []T, in *sourceRead[T], terms []channelTerm, scale float64) int {
	var zero T
	if _, ok := any(zero).(int32); !ok || !haveMixVector || len(in.data) == 0 {
		return 0
	}
	n := len(dst) &^ 7
	if n == 0 {
		return 0
	}
	mixI32Vector((*int32)(unsafe.Pointer(unsafe.SliceData(dst))), n,
		(*int32)(unsafe.Pointer(unsafe.SliceData(in.data))), in.stride, unsafe.SliceData(terms), len(terms), -scale, scale-1)
	return n
}
