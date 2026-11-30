//go:build !arm64 || purego

package flac

func restoreLPCTranspose[T frameSample](_ []T, _ []int64, _, _ uint) (bool, error) {
	return false, nil
}
