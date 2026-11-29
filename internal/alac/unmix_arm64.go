//go:build arm64 && !purego

package alac

import "github.com/BeatGlow/audio/internal/cpu"

func unmixSIMD(left, right []int32, widthShift uint8, mixBits uint32, mixRes int32) int {
	n := len(left) &^ 3
	if n < 16 || mixBits >= 32 || !cpu.HasNEON() {
		return 0
	}
	unmixNEON(&left[0], &right[0], n, int32(widthShift), int32(mixBits), mixRes)
	return n
}

//go:noescape
func unmixNEON(left, right *int32, count int, widthShift, mixBits, mixRes int32)
