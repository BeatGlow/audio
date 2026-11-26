//go:build (!arm64 && !amd64) || purego

package flac

func unpack16(dst []int32, src []byte) { unpack16Go(dst, src) }
func unpack24(dst []int32, src []byte) { unpack24Go(dst, src) }
