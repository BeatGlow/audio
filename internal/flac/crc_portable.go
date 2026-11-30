//go:build (!arm64 && !amd64) || purego

package flac

import "github.com/BeatGlow/audio/internal/crc"

func updateBlock(prefix uint16, p []byte) uint16 {
	return crc.Update16(prefix, p)
}
