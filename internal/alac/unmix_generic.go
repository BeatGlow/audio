//go:build !arm64 || purego

package alac

func unmixSIMD(left, right []int32, widthShift uint8, mixBits uint32, mixRes int32) int {
	return 0
}
