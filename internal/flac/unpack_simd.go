//go:build (arm64 || amd64) && !purego

package flac

func unpack16(dst []int32, src []byte) {
	if vectorUnpack && len(dst) >= 8 {
		n := len(dst) &^ 7
		unpack16Vector(dst[:n], src[:n*2])
		dst, src = dst[n:], src[n*2:]
	}
	unpack16Go(dst, src)
}

func unpack24(dst []int32, src []byte) {
	if vectorUnpack && len(dst) >= 6 {
		// Each load reads 16 bytes and consumes 12. Leave at least
		// two complete samples (six bytes) for the scalar tail.
		n := (len(dst) - 2) &^ 3
		unpack24Vector(dst[:n], src)
		dst, src = dst[n:], src[n*3:]
	}
	unpack24Go(dst, src)
}

//go:noescape
func unpack16Vector(dst []int32, src []byte)

//go:noescape
func unpack24Vector(dst []int32, src []byte)
