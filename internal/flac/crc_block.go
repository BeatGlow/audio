//go:build (arm64 || amd64) && !purego

package flac

import "github.com/BeatGlow/audio/internal/crc"

// bytePowers[i] advances a CRC by 2^i zero bytes.
var bytePowers = func() (powers [64]uint16) {
	powers[0] = 1 << 8
	for i := 1; i < len(powers); i++ {
		prev := powers[i-1]
		powers[i] = multiplyCRC16(prev, prev)
	}
	return powers
}()

// updateBlock advances the prefix CRC past len(p) bytes, then XORs the CRC of
// p. This lets us checksum source buffer ranges in place and discard them
// as soon as the bit reader is done.
func updateBlock(prefix uint16, p []byte) uint16 {
	for i, remaining := 0, len(p); remaining != 0; i, remaining = i+1, remaining>>1 {
		if remaining&1 != 0 {
			prefix = multiplyCRC16(prefix, bytePowers[i])
		}
	}
	return prefix ^ crc.Checksum16(p)
}

func multiplyCRC16(a, b uint16) uint16 {
	var product uint16
	for b != 0 {
		if b&1 != 0 {
			product ^= a
		}
		high := a >> 15
		a = a<<1 ^ ((0 - high) & crc16Poly)
		b >>= 1
	}
	return product
}
