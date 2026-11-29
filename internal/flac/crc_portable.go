//go:build (!arm64 && !amd64) || purego

package flac

func updateBlock(prefix uint16, p []byte) uint16 {
	for _, b := range p {
		prefix = Update16(prefix, b)
	}
	return prefix
}
