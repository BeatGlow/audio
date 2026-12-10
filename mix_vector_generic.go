//go:build purego || (!amd64 && !arm64)

package audio

func mixFloatVector[T Sample](_ []T, _ *sourceRead[T], _ []channelTerm) int { return 0 }

func mixSignedVector[T Sample](_ []T, _ *sourceRead[T], _ []channelTerm, _ float64) int {
	return 0
}
